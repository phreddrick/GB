package browseraccount

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Kill a real writer with the DB open, then reconnect using a new process
// epoch. The parent never calls Close on the child's bbolt handle.
func TestAccountDecisionProcessLoss(t *testing.T) {
	if path := os.Getenv("GB_TEST_ACCOUNT_DECISION_DB"); path != "" {
		s, e := OpenStore(path)
		if e != nil {
			t.Fatal(e)
		}
		if os.Getenv("GB_TEST_ACCOUNT_DECISION_STAGE") == "after" {
			rows, e := s.List("")
			if e != nil || len(rows) != 1 {
				t.Fatal("missing request", e)
			}
			r := rows[0]
			_, e = s.Decide(Decision{ID: r.ID, Username: r.Username, Target: r.Target, Action: "approve"}, nil)
			if e != nil {
				t.Fatal(e)
			}
		}
		_, _ = fmt.Fprintln(os.Stdout, "writer at boundary")
		time.Sleep(time.Minute)
		t.Fatal("parent did not terminate writer")
	}
	for _, stage := range []string{"before", "after"} {
		t.Run(stage, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "private")
			if e := os.Mkdir(dir, 0700); e != nil {
				t.Fatal(e)
			}
			path := filepath.Join(dir, "accounts.db")
			s, e := OpenStore(path)
			if e != nil {
				t.Fatal(e)
			}
			target := Target{Intent: "account"}
			const pass = "process-recovery-fixture"
			id, e := s.Submit("user", pass, target)
			if e != nil {
				t.Fatal(e)
			}
			if e = s.Close(); e != nil {
				t.Fatal(e)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			exe, e := os.Executable()
			if e != nil {
				t.Fatal(e)
			}
			cmd := exec.CommandContext(ctx, exe, "-test.run=^TestAccountDecisionProcessLoss$") //nolint:gosec // own test executable and fixed arguments
			cmd.Env = append(os.Environ(), "GB_TEST_ACCOUNT_DECISION_DB="+path, "GB_TEST_ACCOUNT_DECISION_STAGE="+stage)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			stdout, e := cmd.StdoutPipe()
			if e != nil {
				t.Fatal(e)
			}
			if e = cmd.Start(); e != nil {
				t.Fatal(e)
			}
			line, readErr := bufio.NewReader(stdout).ReadString('\n')
			killErr := cmd.Process.Kill()
			waitErr := cmd.Wait()
			var exit *exec.ExitError
			if readErr != nil || strings.TrimSpace(line) != "writer at boundary" || killErr != nil || !errors.As(waitErr, &exit) || ctx.Err() != nil || strings.Contains(stderr.String(), "DATA RACE") {
				t.Fatal("writer missed expected kill boundary", stage, readErr, killErr, waitErr)
			}
			s, e = OpenStore(path)
			if e != nil {
				t.Fatal(e)
			}
			defer func() { _ = s.Close() }()
			rows, e := s.List("")
			if e != nil || len(rows) != 1 || rows[0].ID != id {
				t.Fatal("lost request", e)
			}
			got, member := s.Directory().Verify("user", pass)
			if stage == "before" && (rows[0].State != "pending" || got != "") || stage == "after" && (rows[0].State != "approved" || got != id || member) {
				t.Fatal("partial account decision")
			}
		})
	}
}
