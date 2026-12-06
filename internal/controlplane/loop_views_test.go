package controlplane

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/owainlewis/machinist/internal/protocol"
	"github.com/owainlewis/machinist/internal/tickets"
)

func TestPipelineLoopRoundTripsThroughSourceAndViews(t *testing.T) {
	rf := newReloadFixture(t)

	// Create a pipeline whose second step is a loop.
	loop := map[string]any{
		"name": "rev-flow",
		"pipeline": map[string]any{
			"description": "Review in a loop, then publish.",
			"steps": []map[string]any{
				{"name": "checkout", "run": "checkout.sh"},
				{
					"name": "review-loop",
					"loop": map[string]any{
						"max_iterations": 5,
						"break_when":     map[string]any{"file": "review.json", "key": "verdict", "value": "accepted"},
						"on_exhaust":     "fail",
						"steps": []map[string]any{
							{"name": "review", "run": "review.sh"},
							{"name": "check", "run": "check.sh"},
						},
					},
				},
				{"name": "publish", "run": "publish.sh"},
			},
		},
	}
	resp, body := rf.call(t, http.MethodPost, "/api/v1/pipelines", rf.token, loop)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/v1/pipelines status = %d: %s", resp.StatusCode, body)
	}

	// The source GET keeps the loop block.
	source := getPipelineSource(t, rf, "rev-flow")
	steps := source["pipeline"].(map[string]any)["steps"].([]any)
	loopStep, ok := steps[1].(map[string]any)["loop"].(map[string]any)
	if !ok {
		t.Fatalf("loop step lost in source: %+v", steps[1])
	}
	if loopStep["max_iterations"] != float64(5) {
		t.Fatalf("max_iterations = %v", loopStep["max_iterations"])
	}
	if children := loopStep["steps"].([]any); len(children) != 2 {
		t.Fatalf("loop children = %+v", children)
	}

	// The pipeline view exposes the loop with its children.
	resp, body = rf.call(t, http.MethodGet, "/api/v1/pipelines", rf.token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/pipelines status = %d: %s", resp.StatusCode, body)
	}
	var listed struct {
		Pipelines []presetView `json:"pipelines"`
	}
	if err := json.Unmarshal(body, &listed); err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, pipeline := range listed.Pipelines {
		if pipeline.Name != "rev-flow" {
			continue
		}
		found = true
		step := pipeline.Steps[1]
		if step.Loop == nil {
			t.Fatalf("loop step has no loop view: %+v", step)
		}
		if step.Loop.MaxIterations != 5 || step.Loop.BreakWhen.File != "review.json" || step.Loop.OnExhaust != "fail" {
			t.Fatalf("loop view = %+v", step.Loop)
		}
		if len(step.Loop.Steps) != 2 || step.Loop.Steps[0].Name != "review" || step.Loop.Steps[1].Name != "check" {
			t.Fatalf("loop children = %+v", step.Loop.Steps)
		}
	}
	if !found {
		t.Fatal("rev-flow missing from GET /api/v1/pipelines")
	}

	// A PUT round trip keeps the loop: read the source, save it back, and the
	// factory still loads the pipeline.
	resp, body = rf.call(t, http.MethodPut, "/api/v1/pipelines/rev-flow", rf.token, map[string]any{"pipeline": source["pipeline"]})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT status = %d: %s", resp.StatusCode, body)
	}
	after := getPipelineSource(t, rf, "rev-flow")
	afterSteps := after["pipeline"].(map[string]any)["steps"].([]any)
	if _, ok := afterSteps[1].(map[string]any)["loop"].(map[string]any); !ok {
		t.Fatalf("loop lost after PUT: %+v", afterSteps[1])
	}
}

func TestBuildMCPStepsShowsLoopChildrenInPlace(t *testing.T) {
	preset := []stepView{{Name: "checkout"}, {Name: "rev"}, {Name: "publish"}}
	run := &tickets.Run{
		Status: tickets.RunSucceeded,
		Stages: []protocol.StageResult{
			{Name: "checkout", State: tickets.RunSucceeded},
			{Name: "rev#1:work", State: tickets.RunSucceeded},
			{Name: "rev#1:approve", State: tickets.RunSucceeded},
			{Name: "rev#2:work", State: tickets.RunSucceeded},
		},
	}
	steps := buildMCPSteps(preset, run, nil)
	var got []string
	for _, step := range steps {
		got = append(got, step.Name+":"+step.State)
	}
	want := []string{"checkout:succeeded", "rev#1:work:succeeded", "rev#1:approve:succeeded", "rev#2:work:succeeded", "publish:skipped"}
	if len(got) != len(want) {
		t.Fatalf("steps = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("steps = %v, want %v", got, want)
		}
	}
}

func TestStepViewsExposeLoopShape(t *testing.T) {
	fac := loopGateFactory()
	views := stepViews(fac, fac.Presets["default"])
	if len(views) != 3 {
		t.Fatalf("views = %+v", views)
	}
	rev := views[1]
	if rev.Loop == nil {
		t.Fatalf("loop step has no loop shape: %+v", rev)
	}
	if rev.Loop.MaxIterations != 2 {
		t.Fatalf("max_iterations = %d", rev.Loop.MaxIterations)
	}
	var children []string
	for _, child := range rev.Loop.Steps {
		children = append(children, child.Name)
	}
	if len(children) != 3 || children[0] != "work" || children[1] != "approve" || children[2] != "finish" {
		t.Fatalf("children = %v", children)
	}
}
