package runner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/owainlewis/machinist/internal/protocol"
)

func loopStep(name string, maxIterations int, onExhaust string, children ...Step) Step {
	return Step{Name: name, Loop: &LoopSpec{
		MaxIterations: maxIterations,
		BreakWhen:     LoopBreak{File: "review.json", Key: "verdict", Value: "accepted"},
		OnExhaust:     onExhaust,
		Steps:         children,
	}}
}

func readEventNames(t *testing.T, dataDirectory, runID string) []string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(dataDirectory, "runs", runID, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, line := range strings.Split(strings.TrimSpace(string(body)), "\n") {
		var event Event
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatal(err)
		}
		if event.Type == "step.started" {
			names = append(names, strings.TrimPrefix(event.Message, "name="))
		}
	}
	return names
}

func stageNames(result RunResult) []string {
	var names []string
	for _, stage := range result.Stages {
		names = append(names, stage.Name)
	}
	return names
}

func TestLoopBreaksOnTheFirstIteration(t *testing.T) {
	result, workspace := run(t, stepsRequest(
		Step{Name: "checkout", Run: "true"},
		loopStep("review-loop", 5, LoopExhaustFail,
			Step{Name: "check", Run: `printf '{"verdict":"accepted"}' > "$MACHINIST_DIR/review.json"`},
		),
	))
	if result.State != StateSucceeded {
		t.Fatalf("result = %+v", result)
	}
	// The loop ran exactly one iteration: the counter shows one check.
	body, err := os.ReadFile(filepath.Join(workspace.Control, "review.json"))
	if err != nil || string(body) != `{"verdict":"accepted"}` {
		t.Fatalf("review.json = %q, err = %v", body, err)
	}
	if got := strings.Join(stageNames(result), ","); got != "checkout,review-loop#1:check" {
		t.Fatalf("stages = %s", got)
	}
}

func TestLoopBreaksOnTheThirdIterationWithMaxFive(t *testing.T) {
	result, workspace := run(t, stepsRequest(
		loopStep("review-loop", 5, LoopExhaustFail,
			Step{Name: "review", Run: `n=$(cat "$MACHINIST_DIR/n" 2>/dev/null || echo 0); echo $((n+1)) > "$MACHINIST_DIR/n"`},
			Step{Name: "revise", Run: `echo revised >> "$MACHINIST_DIR/log"`},
			Step{Name: "check", Run: `n=$(cat "$MACHINIST_DIR/n"); if [ "$n" -ge 3 ]; then printf '{"verdict":"accepted"}' > "$MACHINIST_DIR/review.json"; fi; true`},
		),
	))
	if result.State != StateSucceeded {
		t.Fatalf("result = %+v", result)
	}
	n, err := os.ReadFile(filepath.Join(workspace.Control, "n"))
	if err != nil || strings.TrimSpace(string(n)) != "3" {
		t.Fatalf("iterations = %q, err = %v", n, err)
	}
	var want []string
	for i := 1; i <= 3; i++ {
		want = append(want, "review-loop#"+strconv.Itoa(i)+":review", "review-loop#"+strconv.Itoa(i)+":revise", "review-loop#"+strconv.Itoa(i)+":check")
	}
	if got := strings.Join(stageNames(result), ","); got != strings.Join(want, ",") {
		t.Fatalf("stages = %s, want %s", got, strings.Join(want, ","))
	}
}

func TestLoopExhaustFailFailsTheJob(t *testing.T) {
	result, _ := run(t, stepsRequest(
		loopStep("review-loop", 2, LoopExhaustFail,
			Step{Name: "check", Run: `printf '{"verdict":"revision_needed"}' > "$MACHINIST_DIR/review.json"`},
		),
	))
	if result.State != StateFailed {
		t.Fatalf("result = %+v", result)
	}
	if result.FailedStep != "review-loop" {
		t.Fatalf("FailedStep = %q", result.FailedStep)
	}
	if !strings.Contains(result.Error, "review-loop exhausted 2 iterations without review.json verdict accepted") {
		t.Fatalf("error = %q", result.Error)
	}
}

func TestLoopExhaustContinueRunsTheStepsAfterTheLoop(t *testing.T) {
	result, _ := run(t, stepsRequest(
		loopStep("review-loop", 2, LoopExhaustContinue,
			Step{Name: "check", Run: "true"},
		),
		Step{Name: "after", Run: `echo done > "$MACHINIST_DIR/after"`},
	))
	if result.State != StateSucceeded {
		t.Fatalf("result = %+v", result)
	}
	if got := strings.Join(stageNames(result), ","); got != "review-loop#1:check,review-loop#2:check,after" {
		t.Fatalf("stages = %s", got)
	}
}

func TestLoopChildFailureAbortsTheJob(t *testing.T) {
	result, workspace := run(t, stepsRequest(
		Step{Name: "checkout", Run: "true"},
		loopStep("review-loop", 3, LoopExhaustFail,
			Step{Name: "bad", Run: "exit 3"},
			Step{Name: "never", Run: `echo reached > "$MACHINIST_DIR/reached"`},
		),
	))
	if result.State != StateFailed {
		t.Fatalf("result = %+v", result)
	}
	if result.FailedStep != "review-loop#1:bad" {
		t.Fatalf("FailedStep = %q", result.FailedStep)
	}
	if _, err := os.Stat(filepath.Join(workspace.Control, "reached")); err == nil {
		t.Fatal("the sibling step after the failing child ran")
	}
	if got := strings.Join(stageNames(result), ","); got != "checkout,review-loop#1:bad" {
		t.Fatalf("stages = %s", got)
	}
}

func TestLoopStepPathsLandInTheEventLog(t *testing.T) {
	dataDirectory := t.TempDir()
	workspace := prepare(t, stepsRequest(
		loopStep("review-loop", 1, LoopExhaustContinue,
			Step{Name: "check", Run: "true"},
		),
	))
	result := RunSteps(t.Context(), stepsRequest(
		loopStep("review-loop", 1, LoopExhaustContinue,
			Step{Name: "check", Run: "true"},
		),
	), workspace, dataDirectory)
	if result.State != StateSucceeded {
		t.Fatalf("result = %+v", result)
	}
	names := readEventNames(t, dataDirectory, testRunID)
	joined := strings.Join(names, ",")
	if !strings.Contains(joined, "review-loop#1:check") {
		t.Fatalf("event log step names = %s", joined)
	}
}

func TestLoopSkippedStepsStaySkipped(t *testing.T) {
	result, _ := run(t, stepsRequest(
		loopStep("review-loop", 1, LoopExhaustFail,
			Step{Name: "check", Run: "printf '{}'"},
		),
		Step{Name: "after", Run: "true"},
	))
	// on_exhaust fail ends the job at the loop; "after" is skipped, not run.
	if result.State != StateFailed {
		t.Fatalf("result = %+v", result)
	}
	var after *protocol.StageResult
	for i := range result.Stages {
		if result.Stages[i].Name == "after" {
			after = &result.Stages[i]
		}
	}
	if after == nil || after.State != protocol.StageSkipped {
		t.Fatalf("after = %+v", after)
	}
}
