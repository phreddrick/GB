package game

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/net"
)

type panicIsolationRegistry struct {
	fakeRegistry
	revalidate func()
	shout      func(string)
}

func (r *panicIsolationRegistry) RevalidateSessions(func(net.Identity) bool) {
	if r.revalidate != nil {
		r.revalidate()
	}
}

func (r *panicIsolationRegistry) Shout(text string) {
	if r.shout != nil {
		r.shout(text)
	}
	r.fakeRegistry.Shout(text)
}

type panicIsolationResponder struct{ recordingResponder }

func (*panicIsolationResponder) Send(string) error { panic("injected responder panic") }

type panicIsolationLog struct{ slog.Handler }

func (h panicIsolationLog) Handle(ctx context.Context, record slog.Record) error {
	if record.Message == "turn complete" {
		panic("injected completion logger panic")
	}
	return h.Handler.Handle(ctx, record)
}

// A panic escaping an actor goroutine kills a Go process. Exercise the real
// actor in a test subprocess so each causal guard removal is diagnosable.
func TestCR22PanicBoundaries(t *testing.T) {
	selected := os.Getenv("GB_CR22_TEST_CHILD")
	for _, phase := range []string{"admission", "validation", "refusal-output", "halt-output", "legacy-partial", "player-cleanup", "admin-cleanup", "auth-cleanup", "welcome-cleanup", "turn-publication", "turn-finalization", "shutdown-publication", "shutdown-drain"} {
		if selected != "" && selected != phase {
			continue
		}
		t.Run(phase, func(t *testing.T) {
			if selected == phase {
				runPanicBoundary(t, phase)
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			child := exec.CommandContext(ctx, "/proc/self/exe", "-test.run=^TestCR22PanicBoundaries$", "-test.v")
			child.Env = append(os.Environ(), "GB_CR22_TEST_CHILD="+phase)
			out, err := child.CombinedOutput()
			if err != nil {
				t.Fatalf("%s subprocess did not survive and verify its outcome: %v\n%s", phase, err, out)
			}
			t.Logf("%s", out)
		})
	}
}

func runPanicBoundary(t *testing.T, phase string) {
	t.Helper()
	switch phase {
	case "admission", "validation":
		testCR22Admission(t, phase)
		return
	case "legacy-partial":
		testCR22LegacyPartial(t)
		return
	case "player-cleanup":
		testCR22PlayerCleanup(t)
		return
	}
	s, store, cfg := newTestEngine(t, true)
	before := digest(t, store)
	check := func() {
		t.Helper()
		if actual := digest(t, store); actual != before {
			t.Fatal("unexpected persistent change")
		}
	}
	switch phase {
	case "refusal-output":
		requirePhaseSave(t, s.Quiesce(ctxT(t, 5*time.Second)))
		before = digest(t, store)
		requirePhaseSave(t, s.HandleCommand(ctxT(t, 5*time.Second), 1, 0, "survey", &panicIsolationResponder{}))
		if s.Mode() != ModeQuiesced || s.Metrics().CommandPanics.Value() != 1 {
			t.Fatalf("refusal panic changed the maintenance state: %s", s.Mode())
		}
		check()
		requirePhaseSave(t, s.Resume(ctxT(t, 5*time.Second)))
	case "halt-output":
		onActor(t, s, func() {
			s.testHooks = &testHooks{panicVerb: "@@panic"}
			s.SetRegistry(&panicIsolationRegistry{shout: func(text string) {
				if strings.Contains(text, "SERVER HALTED") {
					panic("secondary halt delivery panic")
				}
			}})
		})
		r := &recordingResponder{}
		requirePhaseSave(t, s.HandleCommand(ctxT(t, 5*time.Second), 1, 0, "@@panic", r))
		reason, stack := s.HaltDetails()
		if s.Mode() != ModeHalted || !strings.Contains(reason, "panic during command") || !strings.Contains(stack, "dispatchCommand") || !strings.Contains(r.text(), "halted") {
			t.Fatalf("primary fault lost: %s %q %q", s.Mode(), reason, r.text())
		}
		if err := s.Stop(ctxT(t, 5*time.Second)); !errors.Is(err, ErrHaltedNotFlushed) {
			t.Fatalf("Stop: %v", err)
		}
		check()
	case "admin-cleanup":
		reg := &panicIsolationRegistry{}
		onActor(t, s, func() { s.SetRegistry(reg) })
		calls := 0
		onActor(t, s, func() {
			// Set after the enclosing opTest finishes its own sweep.
			reg.revalidate = func() {
				calls++
				if calls == 3 { // opTest, turn effects, admin post-operation sweep
					panic("injected admin cleanup failure")
				}
			}
		})
		if err := s.TriggerUpdate(ctxT(t, 5*time.Second)); err != nil {
			t.Fatalf("post-operation panic replaced the confirmed result: %v", err)
		}
		if calls != 3 || s.Mode() != ModeHalted || s.Status().LastCommitSeq != 2 {
			t.Fatalf("cleanup did not halt after the committed update: calls %d, status %+v", calls, s.Status())
		}
		verifyCR22CommittedRestart(t, s, store, cfg.DBPath)
	case "auth-cleanup", "welcome-cleanup":
		auth, err := s.Authenticate(ctxT(t, 5*time.Second), "Testers", "pw-testers", 0)
		requirePhaseSave(t, err)
		if !auth.OK {
			t.Fatal("fixture credentials are invalid")
		}
		ident := net.Identity{PlayerNum: auth.PlayerNum, Governor: 0, God: auth.God,
			Revision: auth.Revision, ExpiresAt: time.Now().Add(time.Minute).Unix()}
		if _, err := s.WelcomeSession(ctxT(t, 5*time.Second), ident); err != nil {
			t.Fatalf("fixture session is invalid: %v", err)
		}
		calls := 0
		onActor(t, s, func() {
			s.SetRegistry(&panicIsolationRegistry{revalidate: func() {
				calls++
				if calls == 2 {
					panic("authority sweep failed")
				}
			}})
		})
		if phase == "welcome-cleanup" {
			msg, err := s.WelcomeSession(ctxT(t, 5*time.Second), ident)
			if msg != "" || !errors.Is(err, ErrHalted) {
				t.Fatalf("authority sweep failure leaked welcome: %q, err %v", msg, err)
			}
		} else {
			result, err := s.Authenticate(ctxT(t, 5*time.Second), "Testers", "pw-testers", 0)
			if result.OK || !errors.Is(err, ErrHalted) {
				t.Fatalf("authority sweep failure did not deny a valid login: allowed %t, err %v", result.OK, err)
			}
		}
		if calls != 2 || s.Mode() != ModeHalted {
			t.Fatalf("authority sweep did not halt: calls %d, mode %s", calls, s.Mode())
		}
		if err := s.Stop(ctxT(t, 5*time.Second)); !errors.Is(err, ErrHaltedNotFlushed) {
			t.Fatalf("halted shutdown: %v", err)
		}
		check()
	case "turn-publication":
		reg := &fakeRegistry{}
		onActor(t, s, func() {
			s.SetRegistry(reg)
			injectCR22PublicationPanic(s, db.CommitKindUpdate)
		})
		err := s.TriggerUpdate(ctxT(t, 5*time.Second))
		reason, stack := s.HaltDetails()
		if !errors.Is(err, ErrHalted) || !strings.Contains(err.Error(), "committed (commit_seq 2)") || !strings.Contains(reason, "committed (commit_seq 2)") {
			t.Fatalf("publication lost the confirmed commit: err=%v reason=%q", err, reason)
		}
		if s.Mode() != ModeHalted || !strings.Contains(stack, "publishCommittedTurn") || strings.Contains(reg.all(), "Finished with update") {
			t.Fatalf("publication panic escaped recovery or released buffered effects: %s %q", s.Mode(), reg.all())
		}
		verifyCR22CommittedRestart(t, s, store, cfg.DBPath)
	case "turn-finalization":
		onActor(t, s, func() { s.logger = slog.New(panicIsolationLog{s.logger.Handler()}) })
		err := s.TriggerUpdate(ctxT(t, 5*time.Second))
		reason, _ := s.HaltDetails()
		if !errors.Is(err, ErrHalted) || !strings.Contains(err.Error(), "committed (commit_seq 2)") || !strings.Contains(reason, "committed (commit_seq 2)") {
			t.Fatalf("known commit was obscured: err=%v reason=%q", err, reason)
		}
		verifyCR22CommittedRestart(t, s, store, cfg.DBPath)
	case "shutdown-publication":
		onActor(t, s, func() { injectCR22PublicationPanic(s, db.CommitKindShutdown) })
		if err := s.Stop(ctxT(t, 5*time.Second)); err != nil {
			t.Fatalf("publication lost the confirmed shutdown commit: %v", err)
		}
		reason, stack := s.HaltDetails()
		rec := commitRecord(t, store)
		if rec.Kind != db.CommitKindShutdown || rec.CommitSeq != 2 || !strings.Contains(reason, "committed (commit_seq 2)") || !strings.Contains(stack, "publishCommittedTurn") {
			t.Fatalf("shutdown did not retain the durable result: record=%+v reason=%q", rec, reason)
		}
		committed := digest(t, store)
		next, cold := reopen(t, s, store, cfg.DBPath)
		if digest(t, cold) != committed || next.Status().LastCommitSeq != 2 {
			t.Fatalf("cold restart did not see the shutdown commit: %+v", next.Status())
		}
	case "shutdown-drain":
		c := &command{sess: &panicIsolationResponder{}, done: make(chan struct{})}
		admin := &adminRequest{reply: make(chan adminResult, 1)}
		onActor(t, s, func() {
			s.cmdCh <- c
			s.adminCh <- admin
			s.drainQueues()
		})
		select {
		case <-c.done:
		default:
			t.Fatal("command waiter stranded by shutdown reply")
		}
		select {
		case res := <-admin.reply:
			if !errors.Is(res.err, ErrEngineStopped) {
				t.Fatalf("shutdown reply: %v", res.err)
			}
		default:
			t.Fatal("admin waiter stranded by another shutdown reply")
		}
		check()
		requirePhaseSave(t, s.Stop(ctxT(t, 5*time.Second)))
		if rec := commitRecord(t, store); rec.Kind != db.CommitKindShutdown || rec.CommitSeq != 2 {
			t.Fatalf("drain panic prevented the orderly commit: %+v", rec)
		}
	default:
		t.Fatalf("unknown phase %s", phase)
	}
}

// Panic on the first clock read after CommitWorld acknowledges success,
// while the actor is still finalizing its memory and before effect delivery.
func injectCR22PublicationPanic(s *State, kind string) {
	s.testHooks = &testHooks{afterCommit: func(committedKind string) {
		if kind == committedKind {
			now := s.now
			s.now = func() time.Time {
				s.now = now
				panic("injected publication clock panic")
			}
		}
	}}
}

func verifyCR22CommittedRestart(t *testing.T, s *State, store *db.Store, path string) {
	t.Helper()
	committed := digest(t, store)
	if err := s.Stop(ctxT(t, 5*time.Second)); !errors.Is(err, ErrHaltedNotFlushed) {
		t.Fatalf("halted shutdown: %v", err)
	}
	if digest(t, store) != committed {
		t.Fatal("halted shutdown flushed unverified state")
	}
	next, cold := reopen(t, s, store, path)
	if digest(t, cold) != committed || next.Status().NumUpdates != 1 || next.Status().LastCommitSeq != 2 {
		t.Fatalf("committed result changed on cold restart: %+v", next.Status())
	}
	requirePhaseSave(t, next.TriggerSegment(ctxT(t, 5*time.Second)))
	if rec := commitRecord(t, cold); rec.CommitSeq != 3 || rec.Turn != 1 || rec.Segment != 1 {
		t.Fatalf("restart repeated or lost a committed update: %+v", rec)
	}
}

func testCR22PlayerCleanup(t *testing.T) {
	t.Helper()
	f := newPlanetCommandFixture(t)
	before := stockpileRecords(t, f)
	planet, star := f.storedPlanet(t), stockpileStar(t, f)
	reg := &panicIsolationRegistry{}
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		f.state.SetRegistry(reg)
		calls := 0
		reg.revalidate = func() {
			calls++
			if calls == 2 { // After the next player's command has already returned.
				panic("injected player cleanup failure")
			}
		}
	})
	out := f.command(t, "transfer 2 x 7")
	if !strings.Contains(out, "transferred") || strings.Contains(out, "not run") || f.state.Mode() != ModeHalted {
		t.Fatalf("known player result or halt lost: %s %q", f.state.Mode(), out)
	}
	if e := f.state.Stop(ctxT(t, 5*time.Second)); !errors.Is(e, ErrHaltedNotFlushed) {
		t.Fatalf("halted shutdown: %v", e)
	}
	want := stockpileExpectedRecords(t, before, planet, star)
	if got := stockpileRecords(t, f); !reflect.DeepEqual(got, want) {
		t.Fatal("durable command record set differs after the session cleanup halt")
	}
}

// Use a real mutating command to prove that sealed admission aborts the
// original invocation and then permits exactly one successful retry.
func testCR22Admission(t *testing.T, phase string) {
	t.Helper()
	f := newPlanetCommandFixture(t)
	before := stockpileRecords(t, f)
	actorBefore := actorEnrollmentSnapshot(t, f.actorEnrollmentFixture)
	planet, star := f.storedPlanet(t), stockpileStar(t, f)
	fired := 0
	inject := func(*command) {
		fired++
		if fired == 1 {
			panic("private fault text")
		}
	}
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		f.state.testHooks = &testHooks{}
		if phase == "admission" {
			f.state.testHooks.afterCommandAdmit = inject
		} else {
			f.state.testHooks.beforeCommandDispatch = inject
		}
	})
	out := f.command(t, "transfer 2 x 7")
	if fired != 1 || f.state.Mode() != ModeServing || !strings.Contains(out, "was not run") || strings.Contains(out, "private fault text") || f.state.Metrics().CommandPanics.Value() != 1 {
		t.Fatalf("pre-dispatch panic: mode %s, calls %d, response %q", f.state.Mode(), fired, out)
	}
	if !reflect.DeepEqual(stockpileRecords(t, f), before) || actorEnrollmentSnapshot(t, f.actorEnrollmentFixture) != actorBefore {
		t.Fatal("admission panic mutated actor or durable records")
	}
	out = f.command(t, "transfer 2 x 7")
	if fired != 2 || !strings.Contains(out, "transferred") || !reflect.DeepEqual(stockpileRecords(t, f), stockpileExpectedRecords(t, before, planet, star)) {
		t.Fatalf("retry did not perform exactly one transfer and AP debit: calls %d, response %q", fired, out)
	}
}

func testCR22LegacyPartial(t *testing.T) {
	t.Helper()
	f := newPlanetCommandFixture(t)
	// In the real command path, only God can rename a planet.
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		race := f.state.races[0]
		race.God = true
		requirePhaseSave(t, f.store.PutRace(race))
	})
	before := stockpileStar(t, f)
	const name = "PanicBoundary"
	// Legacy planet rename writes the changed name first, then spends AP
	// only in actor memory and sends its reply. Panic at that actual reply.
	requirePhaseSave(t, f.state.HandleCommand(ctxT(t, 5*time.Second), 1, 0, "name planet "+name, &panicIsolationResponder{}))
	saved, err := f.store.GetStar(f.star)
	requirePhaseSave(t, err)
	if saved.PlanetNames[f.planet] != name || saved.AP[0] != before.AP[0] {
		t.Fatalf("expected durable name with the old AP balance: name=%q AP=%d (was %d)", saved.PlanetNames[f.planet], saved.AP[0], before.AP[0])
	}
	if actor := stockpileStar(t, f); actor.AP[0]+1 != saved.AP[0] || actor.PlanetNames[f.planet] != name {
		t.Fatalf("did not demonstrate the legacy partial save: name=%q AP=%d", actor.PlanetNames[f.planet], actor.AP[0])
	}
	reason, _ := f.state.HaltDetails()
	if f.state.Mode() != ModeHalted || !strings.Contains(reason, "outcome unknown") {
		t.Fatalf("partial legacy write was misclassified: %s %q", f.state.Mode(), reason)
	}
	if e := f.state.TriggerSegment(ctxT(t, 5*time.Second)); !errors.Is(e, ErrHalted) {
		t.Fatalf("halted actor accepted another turn: %v", e)
	}
	partial := digest(t, f.store)
	if e := f.state.Stop(ctxT(t, 5*time.Second)); !errors.Is(e, ErrHaltedNotFlushed) {
		t.Fatalf("halted shutdown: %v", e)
	}
	if digest(t, f.store) != partial {
		t.Fatal("halted shutdown replaced the demonstrated partial legacy state")
	}
}
