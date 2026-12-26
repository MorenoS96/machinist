package e2e

import (
	"fmt"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/owainlewis/machinist/internal/protocol"
	"github.com/owainlewis/machinist/internal/tickets"
)

// installLoopGatePipeline adds a pipeline whose loop's last child is a gate, so
// approving the gate is what closes the iteration. The loop's first child writes
// the break verdict into review.json and a commit into the workspace, which is
// what the gate's checkpoint restores on the resumed run. verdict is what the
// first round writes; a later round accepts, so a job that runs a second round
// still ends merged. iterations is the loop's max_iterations.
func installLoopGatePipeline(t *testing.T, directory, name, verdict string, iterations int) {
	t.Helper()
	writeFile(t, filepath.Join(directory, "pipelines/"+name+".yaml"), fmt.Sprintf(`description: A loop that pauses at a gate, then publishes and merges.
timeout: 60m
steps:
  - name: checkout
    timeout: 5m
    run: checkout.sh

  - name: rev
    loop:
      max_iterations: %d
      break_when:
        file: review.json
        key: verdict
        value: accepted
      on_exhaust: continue
      steps:
        - name: work
          run: |
            # The round commits, so the gate checkpoint holds a real patch:
            # restoring a checkpoint whose patch is only empty commits makes
            # git am fail with "Patch is empty".
            if [ -f verdict.txt ]; then verdict=accepted; else verdict=%s; fi
            printf '{"verdict":"%%s"}\n' "$verdict" > "$MACHINIST_DIR/review.json"
            echo round >> verdict.txt
            git add verdict.txt
            git commit --quiet -m "round"
        - name: approve
          gate:
            # A gate needs a timeout so the control plane can sweep a job that
            # is never approved (docs/factory.md, gates item 5).
            message: Ship this round?
            timeout: 24h

  - name: publish
    timeout: 10m
    run: publish.sh

  - name: merge-gate
    timeout: 10m
    run: merge-gate.sh

  - name: merge
    timeout: 5m
    run: machinist merge --without-review --require-gate
`, iterations, verdict), 0o600)
}

// loopRuns returns every run of a job in the order they were recorded.
func loopRuns(t *testing.T, s *system, id string) []tickets.Run {
	t.Helper()
	runs, err := s.store.Runs(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return runs
}

// approveGate approves a waiting job through the control plane's approve API.
func approveGate(t *testing.T, s *system, id string) {
	t.Helper()
	status, body := s.call(t, http.MethodPost, "/api/v1/tickets/"+id+"/approve", nil)
	if status != http.StatusOK {
		t.Fatalf("approve = %d: %s", status, body)
	}
}

// A gate that closes a loop iteration pauses the job at the gate. Approving it
// must not run the next iteration when the break condition is already met, and
// the job must then finish.
func TestLoopGateClosingAnIterationBreaksBeforeTheNextOne(t *testing.T) {
	s := startWith(t, options{claude: claudeScript, factory: func(t *testing.T, directory string) {
		installLoopGatePipeline(t, directory, "loop-gate-accepted", "accepted", 3)
	}})
	ticket := s.createTicketWithPipeline(t, "loop-gate-accepted")

	waiting := s.waitForState(t, ticket.ID, tickets.StateWaiting)
	if waiting.Gate == nil || waiting.Gate.Step != "rev#1:approve" {
		t.Fatalf("gate = %+v", waiting.Gate)
	}
	runs := loopRuns(t, s, ticket.ID)
	if len(runs) != 1 {
		t.Fatalf("runs while waiting = %d, want 1", len(runs))
	}
	// Only iteration 1's children ran; the loop paused at its gate and the
	// steps after it are recorded as skipped.
	if got := stepStates(runs[0]); got != "checkout=succeeded rev#1:work=succeeded rev#1:approve="+protocol.StageWaiting+" publish="+protocol.StageSkipped+" merge-gate="+protocol.StageSkipped+" merge="+protocol.StageSkipped {
		t.Fatalf("paused run steps = %s", got)
	}

	approveGate(t, s, ticket.ID)

	done := s.waitForState(t, ticket.ID, tickets.StateDone)
	runs = loopRuns(t, s, ticket.ID)
	if len(runs) != 2 {
		t.Fatalf("runs after approve = %d, want 2", len(runs))
	}
	resumed := runs[1]
	if resumed.Status != tickets.RunSucceeded {
		t.Fatalf("resumed run = %+v", resumed)
	}
	if got := stepStates(resumed); got != "checkout=succeeded rev#1:work="+protocol.StageSkipped+" rev#1:approve="+protocol.StageSkipped+" publish=succeeded merge-gate=succeeded merge=succeeded" {
		t.Fatalf("resumed run steps = %s, want iteration 1 skipped and no iteration 2", got)
	}
	if merged := s.github.Merged(); len(merged) != 1 {
		t.Fatalf("merged = %v, want one pull request", merged)
	}
	if done.Branch() == "" {
		t.Fatalf("done job has no branch: %+v", done)
	}
}

// The other side: the break condition is not met, so approving the gate runs
// the next iteration, which pauses at its own gate, and the job finishes only
// after that iteration is approved too.
func TestLoopGateRunsTheNextIterationWhenTheBreakIsNotMet(t *testing.T) {
	s := startWith(t, options{claude: claudeScript, factory: func(t *testing.T, directory string) {
		installLoopGatePipeline(t, directory, "loop-gate-continue", "revision_needed", 2)
	}})
	ticket := s.createTicketWithPipeline(t, "loop-gate-continue")

	waiting := s.waitForState(t, ticket.ID, tickets.StateWaiting)
	if waiting.Gate == nil || waiting.Gate.Step != "rev#1:approve" {
		t.Fatalf("gate = %+v", waiting.Gate)
	}

	approveGate(t, s, ticket.ID)

	// The job waits again, at the second iteration's gate.
	second := s.waitForState(t, ticket.ID, tickets.StateWaiting)
	if second.Gate == nil || second.Gate.Step != "rev#2:approve" {
		t.Fatalf("gate after iteration 2 = %+v", second.Gate)
	}
	// The resumed run reached iteration 2 instead of stopping at the gate.
	runs := loopRuns(t, s, ticket.ID)
	if len(runs) != 2 {
		t.Fatalf("runs after the first approve = %d, want 2", len(runs))
	}
	if got := stepStates(runs[1]); got != "checkout=succeeded rev#1:work="+protocol.StageSkipped+" rev#1:approve="+protocol.StageSkipped+" rev#2:work=succeeded rev#2:approve="+protocol.StageWaiting+" publish="+protocol.StageSkipped+" merge-gate="+protocol.StageSkipped+" merge="+protocol.StageSkipped {
		t.Fatalf("second run steps = %s, want iteration 2 to run and pause at its gate", got)
	}

	approveGate(t, s, ticket.ID)

	s.waitForState(t, ticket.ID, tickets.StateDone)
	runs = loopRuns(t, s, ticket.ID)
	if len(runs) != 3 {
		t.Fatalf("runs after the second approve = %d, want 3", len(runs))
	}
	// The loop is done, so the run resumes at the first step after it and the
	// loop step itself is recorded as skipped.
	if got := stepStates(runs[2]); got != "checkout=succeeded rev="+protocol.StageSkipped+" publish=succeeded merge-gate=succeeded merge=succeeded" {
		t.Fatalf("final run steps = %s, want the loop closed at max_iterations and the steps after it run", got)
	}
	if merged := s.github.Merged(); len(merged) != 1 {
		t.Fatalf("merged = %v, want the one pull request the last run published", merged)
	}
}
