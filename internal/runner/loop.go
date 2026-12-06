package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/owainlewis/machinist/internal/protocol"
)

// loopOutcome is what one loop step's execution produced: the stage entries
// of every executed child instance, and either a completed loop or the way
// the run ended at it (a failed or cancelled child, or a gate pause).
type loopOutcome struct {
	entries  []protocol.StageResult
	triggers []protocol.TriggerRequest
	stopped  bool
	state    State
	// failedStep and errorText describe a stopped run; gate holds the pause
	// when a gate child paused it.
	gate       gateOutcome
	report     *protocol.Report
	checkpoint *protocol.Checkpoint
	failedStep string
	errorText  string
}

// runLoopStep runs a loop step's children in order, up to MaxIterations
// times, and evaluates the break condition after each full iteration. Every
// executed child instance gets a stage entry named by its step path
// loopName#i:childName, which is also the name in the event log and the
// checkpoint.
func runLoopStep(ctx context.Context, request RunRequest, step Step, index int, workspace Workspace, dataDirectory string, log *eventLog, deadline time.Time) loopOutcome {
	out := loopOutcome{}
	loop := step.Loop
	for iteration := 1; iteration <= loop.MaxIterations; iteration++ {
		for _, child := range loop.Steps {
			// The step path is the instance's display name everywhere.
			childStep := child
			childStep.Name = fmt.Sprintf("%s#%d:%s", step.Name, iteration, child.Name)
			switch {
			case childStep.Gate != nil:
				out.gate = pauseAtGate(ctx, request, childStep, workspace, log)
				out.entries = append(out.entries, out.gate.entry)
				if out.gate.entry.State == string(StateWaiting) {
					out.stopped = true
					return out
				}
				if out.gate.entry.State != string(StateSucceeded) {
					out.stopped = true
					out.state = State(out.gate.entry.State)
					out.failedStep = childStep.Name
					out.errorText = fmt.Sprintf("step %s: %s", childStep.Name, out.gate.entry.Error)
					return out
				}
			case childStep.Trigger != nil:
				entry, trigger := triggerEntry(ctx, request, childStep, log)
				out.entries = append(out.entries, entry)
				if entry.State == string(StateCancelled) {
					out.stopped = true
					out.state = StateCancelled
					out.failedStep = childStep.Name
					out.errorText = fmt.Sprintf("step %s: %s", childStep.Name, entry.Error)
					return out
				}
				out.triggers = append(out.triggers, *trigger)
			default:
				if stopped := out.runActionChild(ctx, request, childStep, index, workspace, dataDirectory, log, deadline); stopped {
					return out
				}
			}
		}
		if loopBreakMet(workspace.Control, loop.BreakWhen) {
			return out
		}
	}
	if loop.OnExhaust == LoopExhaustContinue {
		return out
	}
	entry := protocol.StageResult{
		Name:  step.Name,
		Kind:  "step",
		State: string(StateFailed),
		Error: fmt.Sprintf("loop %s exhausted %d iterations without %s %s %s", step.Name, loop.MaxIterations, loop.BreakWhen.File, loop.BreakWhen.Key, loop.BreakWhen.Value),
	}
	out.entries = append(out.entries, entry)
	out.stopped = true
	out.state = StateFailed
	out.failedStep = step.Name
	out.errorText = entry.Error
	return out
}

// runActionChild runs one loop child that is a command. It reports whether
// the child ended the run: a failure fails the job at the child's step path,
// with the same report and checkpoint capture a top-level failure gets.
func (out *loopOutcome) runActionChild(ctx context.Context, request RunRequest, childStep Step, index int, workspace Workspace, dataDirectory string, log *eventLog, deadline time.Time) bool {
	workspace.Environment = freshToken(ctx, request, workspace.Environment)
	beforeResult, _ := readControlFile(workspace.Control, "result.md")
	stderr := &lastLine{}
	result, err := runStep(ctx, request, childStep, workspace, dataDirectory, log, time.Until(deadline), stderr)
	if result.State == "" {
		result.State = StateFailed
	}
	entry := protocol.StageResult{Name: childStep.Name, Kind: "step", State: string(result.State), DurationMillis: result.DurationMillis}
	stepUsage(workspace.Control, &entry)
	if result.State == StateSucceeded {
		out.entries = append(out.entries, entry)
		return false
	}
	if err != nil {
		entry.Error = err.Error()
	}
	// A failed step's own last word on stderr is usually why it failed.
	if said := stderr.String(); said != "" && result.State == StateFailed {
		entry.Error = strings.TrimPrefix(entry.Error+": "+said, ": ")
	}
	out.entries = append(out.entries, entry)
	out.stopped = true
	out.state = result.State
	out.failedStep = childStep.Name
	out.errorText = fmt.Sprintf("step %s: %s", childStep.Name, entry.Error)
	if result.State == StateFailed || result.State == StateTimedOut {
		if summary, readErr := readControlFile(workspace.Control, "result.md"); readErr == nil && summary != "" && summary != beforeResult {
			out.report = &protocol.Report{Outcome: protocol.OutcomeFailed, Summary: summary, FailedStep: childStep.Name}
		}
		if canCheckpointStep(request.Steps, index) {
			if cp, cpErr := captureCheckpoint(workspace, request.Branch, request.BaseBranch, childStep.Name); cpErr == nil {
				out.checkpoint = cp
			}
		}
	}
	return true
}

// loopBreakMet reports whether a loop's break condition is met: the control
// file parses as JSON and its top-level string field Key equals Value. A
// missing file, bad JSON, or another value does not break the loop.
func loopBreakMet(directory string, b LoopBreak) bool {
	body, err := readControlFile(directory, b.File)
	if err != nil || body == "" {
		return false
	}
	var doc map[string]any
	if json.Unmarshal([]byte(body), &doc) != nil {
		return false
	}
	value, _ := doc[b.Key].(string)
	return value == b.Value
}
