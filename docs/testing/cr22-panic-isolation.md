# CR-22 panic isolation and outcome boundaries

[Issue #61](https://github.com/phreddrick/GB/issues/61) concerns survival of
the actor and honest outcomes after a panic. The baseline is
`1af437f4a7cf4b1fef0d4f75670b991dd1970143` (PR #113). The
[original review](../architecture/go-code-review.md) describes the earlier
unguarded actor. The [migration plan](../architecture/microservices-migration-plan.md)
§8 and Phase 3a describe the eventual staging and recovery design.
The existing [CR-18 boundary](../architecture/adr/0009-atomic-turn-commit.md)
already fences turns, commits the world atomically, and compares the complete
commit record (including the RNG checkpoint) on readback.

## Dispatch inventory

The baseline and candidate share the same 62 dispatch branches and 63
registered spellings. `send` and `telegram` share one branch. An unmatched
request also runs inside dispatch containment. The following groups identify
entry points; individual verbs can have both checked and legacy branches.
A query-like name is insufficient to grant pre-mutation treatment.

| Family | Registered spellings |
| --- | --- |
| Session, reporting or presentation | `who quit help examine survey map orbit zoom analysis max relation profile treasury victory rst` |
| Communications and inbox | `announce broadcast shout telegram send read` |
| Construction and economy | `build upgrade make mod sell bid` |
| Surface movement | `move deploy walk` |
| Ship, navigation and combat | `order fire bombard defend detonate cew land launch load unload jettison mount unmount scrap capture dock fuel` |
| World, governance and scope | `dump transfer route declare tech power block name toggle cs autoreport enslave capital mobilize dissolve explore` |

The admission-to-dispatch boundary is shared in
[`go/internal/game/state.go`](../../go/internal/game/state.go).
Existing authenticated-session revision, expiry, governor and cancellation
checks retain their order. The actor still claims a queued request before
checking its context, and remains the only request executor. Cleanup completes
before the command's done channel closes. Each typed admin request publishes
one reply, and a canceled request never runs. Handler planning, including a
legacy branch of a partly migrated verb, is inside dispatch. The outer actor
does not infer from a handler name that planning was side-effect-free.

## Panic-phase matrix

| Boundary and proof | Actor, durable and reporting policy | Witness |
| --- | --- | --- |
| Command admission, context/authority validation or refusal output before dispatch | Command does not run. Keep the existing mode. No world writes, RNG draws, AP or handler output. Report a bounded internal error identifying the refusal if the responder is usable. | `TestCR22PanicBoundaries/admission`, `validation`, `refusal-output`; GB1-01/04 and disconnect ordering tests |
| Legacy handler after dispatch without a proven outcome | HALT immediately. Preserve whatever actor and durable records exist. Never claim success, a rollback or a safe retry. Skip shutdown flush. Prior legacy output can already have escaped. | `halt-output`, `legacy-partial`; the real rename saves the name, debits AP only in memory, then panics at reply |
| Checked command, store confirms precommit rejection or abort | Keep the operation's existing typed outcome and preimage checks. A private proposed record set is never installed. A storage, integrity or panic failure keeps that operation's fail-closed policy. Ordinary stale/deferred or validation returns retain their existing policy. | `TestStockpileTransferFaultsAndNoStaleFlush`, `TestStockpileTransferInstallationAndResponseFailures`, checked-command package suites |
| Checked command after confirmed persistence | Keep committed records. The handler keeps its existing actor identity/generation and preimage checks before install. A failed install or report must keep the committed diagnosis and HALT where that handler already requires it. A later session cleanup panic cannot rewrite the result. | Checked-command installation and response tests; `player-cleanup` uses an actual stockpile transaction and durable AP debit |
| Checked command uncertain write or unreadable readback | Keep uncertainty, taint the store handle as applicable, do not install or report success, and HALT without a shutdown flush. Readback visibility is diagnostic only. | `stockpile.commit-error` and unavailable `command.readback` in `TestStockpileTransferFaultsAndNoStaleFlush`; CR-17 readback tests |
| Typed admin body, including startup/init, maintenance and enrollment operations | Existing actor guard and operation-specific durability/authorization apply. A generic panic supplies no proof of rollback. A post-return authority sweep runs separately. It HALTs on panic and preserves the typed operation result. Auth, session validation and welcome fail closed when the sweep fails. | `admin-cleanup`, `auth-cleanup`, `welcome-cleanup`; maintenance and enrollment suites |
| Scheduled or admin update/segment, body or fence failure before commit | Keep CR-18 fence and rollback/reload policy, drop unpublished turn effects and allocation proposals, HALT. A reload failure leaves memory untrusted. | `TestTurnPanicRollsBackToLastCommit`, `TestTurnPanicHaltsAndKeepsSchedule`, scheduled/fence/real-process tests |
| World transaction panic/error, certain abort or unresolved readback | Existing CR-18 complete-record comparison. A proved unchanged durable record may be reported as an abort. A missing, malformed, unexpected or merely visible candidate after an unconfirmed operation remains uncertain. No success effects, no stale flush. | `TestPanicInsideCommitTransactionWritesNothing`, CR-18 missing/malformed record, failed reload and checkpoint tests |
| Confirmed world commit, memory publication, delivery or turn finalization | Retain the returned durable identity before publishing actor records, status, or gauges. A publication panic can leave the actor snapshot stale. The halt reason and typed admin error identify the committed sequence. No replay, rollback, or stale shutdown flush; live notifications remain best effort. Readback visibility after an unconfirmed write still cannot establish durability. | `turn-publication`, `turn-finalization`, `TestNotificationPanicAfterCommitKeepsTheCommit`, first cold reopen and exactly one next segment |
| Session cleanup and outer reports | The request has an established result. Revocation runs under a separate HALT boundary. Logging, halt broadcast, and reporting a known refusal cannot replace the result or escape their boundary. | `player-cleanup`, `admin-cleanup`, `halt-output`, `auth-cleanup` |
| Orderly shutdown and drain | A panicking refusal responder cannot strand other queued requests or prevent the one authorized flush. HALTED keeps the no-flush path. A confirmed shutdown flush stays confirmed if its final memory publication panics; the halt diagnosis records its sequence. | `shutdown-drain`, `shutdown-publication`, `TestShutdownCommitPanicIsClassified`, real process crash tests and other STOP checks |

The recovery unit is an actor request, not the process, transport goroutines,
runtime-fatal faults, or arbitrary out-of-process observers. The proof of a
no-write admission is the code boundary. It is not inferred from a matching
bbolt digest after arbitrary legacy handlers have run.

## Remaining command ownership work

HALTED shutdown deliberately skips the in-memory flush. A previous legacy
command can have returned success with effects that were still only in
memory, such as an AP debit. If a later request HALTs the engine, those
earlier effects can be lost on restart even though their command already
reported success. Atomic turns and panic isolation cannot recover those
effects. Durable command staging and acknowledgement remain #38/#46 work.

The candidate meets #61's panic isolation and fail-closed policy at the actor
boundary. It keeps the one-operation guard for all dispatch branches. No
generic legacy command after dispatch is eligible for continuation based on
its name, an error message, or store visibility alone. The remaining split
writes (for example rename name/AP, construction allocation and orbit heads,
and unconverted combat or navigation effects) need #38 and #43–#46 to make
their after-mutation aborts provable. These still HALT through #61. The Phase
3a proposal to discard any staged command and continue, with repeated-panic
escalation across independent staged commands, belongs to general staging in
[#46](https://github.com/phreddrick/GB/issues/46). This patch opens no retry
path after uncertain or inconsistent state. It adds no storage or protocol
schema, write route, balance change, or live rollout.
