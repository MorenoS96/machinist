package controlplane

import (
	"net/http"
	"testing"
	"time"

	"github.com/owainlewis/machinist/internal/factory"
	"github.com/owainlewis/machinist/internal/protocol"
	"github.com/owainlewis/machinist/internal/runner"
	"github.com/owainlewis/machinist/internal/tickets"
)

// loopGateFactory has two loop pipelines: "default" has a gate with a
// following sibling, "loopend" has the gate as its loop's last child.
func loopGateFactory() *factory.Factory {
	gate := func() *runner.Gate {
		return &runner.Gate{Message: "Ship this round?", TimeoutMillis: int64((24 * time.Hour).Milliseconds())}
	}
	return &factory.Factory{
		Presets: map[string]factory.Preset{
			"default": {
				Name: "default",
				Steps: []runner.Step{
					{Name: "checkout", Run: "true"},
					{Name: "rev", Loop: &runner.LoopSpec{
						MaxIterations: 2,
						BreakWhen:     runner.LoopBreak{File: "review.json", Key: "verdict", Value: "accepted"},
						OnExhaust:     runner.LoopExhaustFail,
						Steps: []runner.Step{
							{Name: "work", Run: "true"},
							{Name: "approve", Gate: gate()},
							{Name: "finish", Run: "true"},
						},
					}},
					{Name: "publish", Run: "true"},
				},
			},
			"loopend": {
				Name: "loopend",
				Steps: []runner.Step{
					{Name: "checkout", Run: "true"},
					{Name: "rev", Loop: &runner.LoopSpec{
						MaxIterations: 2,
						BreakWhen:     runner.LoopBreak{File: "review.json", Key: "verdict", Value: "accepted"},
						OnExhaust:     runner.LoopExhaustFail,
						Steps: []runner.Step{
							{Name: "work", Run: "true"},
							{Name: "approve", Gate: gate()},
						},
					}},
					{Name: "publish", Run: "true"},
				},
			},
		},
		Files: map[string]string{},
	}
}

func (f *fixture) useLoopGateFactory() {
	fac := loopGateFactory()
	f.server.factory = fac
	f.server.presets = presetViews(fac)
	f.server.engine.Factory = fac
	f.server.intake.Update("default", []string{"owner/repo"}, fac.Preset)
}

// pauseJobAtStepGate creates a job on the given preset, assigns its run, and
// completes the run as waiting at the loop gate step path gateStep.
func pauseJobAtStepGate(t *testing.T, f *fixture, key, preset, gateStep string) tickets.Ticket {
	t.Helper()
	f.connect(t)
	request := runRequest(key)
	request.Preset = preset
	response, body := f.call(t, http.MethodPost, "/machinist/run", f.token, request)
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("run = %d: %s", response.StatusCode, body)
	}
	created := decodeJob(t, body)
	if _, err := f.store.QueueRun(t.Context(), created.ID, protocol.StepsHarness); err != nil {
		t.Fatal(err)
	}
	runReq, err := f.server.engine.Assign(t.Context(), "runner-1", []string{protocol.StepsHarness}, nil, false)
	if err != nil || runReq == nil || runReq.TicketID != created.ID {
		t.Fatalf("assign = %+v (want ticket %s), err = %v", runReq, created.ID, err)
	}
	completion := protocol.Completion{
		State:    tickets.RunWaiting,
		GateStep: gateStep,
		Checkpoint: &protocol.Checkpoint{
			FailedStep: gateStep,
			HeadSHA:    "1111111",
			BaseRef:    "origin/main",
			BaseSHA:    "0000000",
			Patch:      []byte("loop-patch"),
		},
		Stages: []protocol.StageResult{
			{Name: "checkout", Kind: "step", State: "succeeded"},
			{Name: gateStep, Kind: "gate", State: protocol.StageWaiting},
		},
	}
	if resp, body := f.call(t, http.MethodPost, "/api/v1/runs/"+runReq.RunID+"/complete", f.token, completion); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("complete = %d: %s", resp.StatusCode, body)
	}
	tk, err := f.store.Ticket(t.Context(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if tk.State != tickets.StateWaiting {
		t.Fatalf("ticket state = %q, want waiting", tk.State)
	}
	return tk
}

// approveAndResumeStep approves the job and returns the step the resumed run
// starts from.
func approveAndResumeStep(t *testing.T, f *fixture, id string) string {
	t.Helper()
	resp, body := f.call(t, http.MethodPost, "/api/v1/tickets/"+id+"/approve", f.token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("approve = %d: %s", resp.StatusCode, body)
	}
	if _, err := f.store.QueueRun(t.Context(), id, protocol.StepsHarness); err != nil {
		t.Fatal(err)
	}
	resumed, err := f.server.engine.Assign(t.Context(), "runner-1", []string{protocol.StepsHarness}, nil, false)
	if err != nil || resumed == nil {
		t.Fatalf("resumed assign = %+v, err = %v", resumed, err)
	}
	return resumed.ResumeFromStep
}

func TestGateInsideLoopApproveResumesAtTheRightStep(t *testing.T) {
	f := newFixture(t)
	f.useLoopGateFactory()

	// A gate with a following sibling in the same iteration resumes at that
	// sibling's step path.
	tk := pauseJobAtStepGate(t, f, "loop-gate-1", "default", "rev#1:approve")
	if got := approveAndResumeStep(t, f, tk.ID); got != "rev#1:finish" {
		t.Fatalf("resumed from %q, want rev#1:finish", got)
	}

	// A gate that closes a non-final iteration resumes at the first child of
	// the next iteration.
	tk = pauseJobAtStepGate(t, f, "loop-gate-2", "loopend", "rev#1:approve")
	if got := approveAndResumeStep(t, f, tk.ID); got != "rev#2:work" {
		t.Fatalf("resumed from %q, want rev#2:work", got)
	}

	// A gate that closes the last iteration resumes at the first step after
	// the loop.
	tk = pauseJobAtStepGate(t, f, "loop-gate-3", "loopend", "rev#2:approve")
	if got := approveAndResumeStep(t, f, tk.ID); got != "publish" {
		t.Fatalf("resumed from %q, want publish", got)
	}
}

func TestGateInsideLoopDenyCancelsTheJob(t *testing.T) {
	f := newFixture(t)
	f.useLoopGateFactory()

	tk := pauseJobAtStepGate(t, f, "loop-gate-deny", "default", "rev#1:approve")
	resp, body := f.call(t, http.MethodPost, "/api/v1/tickets/"+tk.ID+"/deny", f.token, map[string]string{"reason": "no"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("deny = %d: %s", resp.StatusCode, body)
	}
	denied := decodeTicket(t, body)
	if denied.State != tickets.StateCancelled || denied.Gate == nil || denied.Gate.Decision != tickets.GateDecisionDenied {
		t.Fatalf("denied = %+v", denied)
	}
}
