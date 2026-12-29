package controlplane

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/owainlewis/machinist/internal/factory"
	"github.com/owainlewis/machinist/internal/protocol"
	"github.com/owainlewis/machinist/internal/runner"
	"github.com/owainlewis/machinist/internal/tickets"
)

// mcpLoopFactory has a "default" preset whose second step is a loop with two
// children, and a "nested" preset whose loop child is itself a loop.
func mcpLoopFactory() *factory.Factory {
	return &factory.Factory{
		Presets: map[string]factory.Preset{
			"default": {
				Name: "default",
				Steps: []runner.Step{
					{Name: "checkout", Run: "true"},
					{Name: "rev", Loop: &runner.LoopSpec{
						MaxIterations: 3,
						Steps: []runner.Step{
							{Name: "work", Run: "true"},
							{Name: "finish", Run: "true"},
						},
					}},
					{Name: "publish", Run: "true"},
				},
			},
			"nested": {
				Name: "nested",
				Steps: []runner.Step{
					{Name: "rev", Loop: &runner.LoopSpec{
						MaxIterations: 2,
						Steps: []runner.Step{
							{Name: "work", Run: "true"},
							{Name: "inner", Loop: &runner.LoopSpec{
								MaxIterations: 4,
								Steps: []runner.Step{
									{Name: "review", Run: "true"},
									{Name: "check", Run: "true"},
								},
							}},
						},
					}},
				},
			},
		},
		Files: map[string]string{},
	}
}

func (f *fixture) useMCPLoopFactory() {
	fac := mcpLoopFactory()
	f.server.factory = fac
	f.server.presets = presetViews(fac)
	f.server.engine.Factory = fac
	f.server.intake.Update("default", []string{"owner/repo"}, fac.Preset)
}

// createLoopJob creates a job on the given preset and returns it, before any
// run exists.
func (f *fixture) createLoopJob(t *testing.T, key, preset string) tickets.Ticket {
	t.Helper()
	f.connect(t)
	request := runRequest(key)
	request.Preset = preset
	response, body := f.call(t, http.MethodPost, "/machinist/run", f.token, request)
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("run = %d: %s", response.StatusCode, body)
	}
	job := decodeJob(t, body)
	ticket, err := f.store.Ticket(t.Context(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	return ticket
}

// startJobRun creates a job and a claimed run for it, returning the run id.
func (f *fixture) startJobRun(t *testing.T, key, preset string) (tickets.Ticket, string) {
	t.Helper()
	ticket := f.createLoopJob(t, key, preset)
	if _, err := f.store.QueueRun(t.Context(), ticket.ID, protocol.StepsHarness); err != nil {
		t.Fatal(err)
	}
	runReq, err := f.server.engine.Assign(t.Context(), "runner-1", []string{protocol.StepsHarness}, nil, false)
	if err != nil || runReq == nil || runReq.TicketID != ticket.ID {
		t.Fatalf("assign = %+v (want ticket %s), err = %v", runReq, ticket.ID, err)
	}
	return ticket, runReq.RunID
}

func (f *fixture) mcpJobSteps(t *testing.T, id string) []mcpJobStep {
	t.Helper()
	detail := decodeMCPToolJSON[mcpJobDetail](t, f.mcpTool(t, f.token, "get_job", map[string]any{"id": id}))
	return detail.Steps
}

func findStep(steps []mcpJobStep, name string) (mcpJobStep, bool) {
	for _, step := range steps {
		if step.Name == name {
			return step, true
		}
	}
	return mcpJobStep{}, false
}

func stepNames(steps []mcpJobStep) []string {
	names := make([]string, 0, len(steps))
	for _, step := range steps {
		names = append(names, step.Name)
	}
	return names
}

// 1. A loop preset with no run yet reports the loop step with its planned
// children, in the exact shape the HTTP job detail reports.
func TestMCPGetJobShowsLoopStepBeforeAnyRun(t *testing.T) {
	f := newFixture(t)
	f.useMCPLoopFactory()
	ticket := f.createLoopJob(t, "loop-pending", "default")

	steps := f.mcpJobSteps(t, ticket.ID)
	got := stepNames(steps)
	want := []string{"checkout", "rev", "publish"}
	if !slices.Equal(got, want) {
		t.Fatalf("steps = %v, want %v", got, want)
	}

	loop, ok := findStep(steps, "rev")
	if !ok {
		t.Fatal("loop step rev missing")
	}
	if loop.Loop == nil {
		t.Fatalf("loop step has no loop block: %+v", loop)
	}
	if loop.Loop.MaxIterations != 3 {
		t.Fatalf("max_iterations = %d, want 3", loop.Loop.MaxIterations)
	}
	if len(loop.Loop.Steps) != 2 || loop.Loop.Steps[0].Name != "work" || loop.Loop.Steps[1].Name != "finish" {
		t.Fatalf("loop children = %+v", loop.Loop.Steps)
	}
	for _, child := range loop.Loop.Steps {
		if child.State != "pending" {
			t.Fatalf("loop child %q state = %q, want pending", child.Name, child.State)
		}
	}

	raw, err := json.Marshal(steps)
	if err != nil {
		t.Fatal(err)
	}
	wantJSON := `[{"name":"checkout","state":"pending"},{"name":"rev","state":"pending","loop":{"max_iterations":3,"steps":[{"name":"work","state":"pending"},{"name":"finish","state":"pending"}]}},{"name":"publish","state":"pending"}]`
	if string(raw) != wantJSON {
		t.Fatalf("loop step JSON = %s\nwant           = %s", raw, wantJSON)
	}

	// The MCP block matches what the HTTP job detail reports for the same step.
	response, body := f.call(t, http.MethodGet, "/api/v1/tickets/"+ticket.ID, f.token, nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("ticket detail = %d: %s", response.StatusCode, body)
	}
	var detail struct {
		Steps []stepView `json:"steps"`
	}
	if err := json.Unmarshal(body, &detail); err != nil {
		t.Fatal(err)
	}
	if len(detail.Steps) != 3 || detail.Steps[1].Name != "rev" || detail.Steps[1].Loop == nil {
		t.Fatalf("HTTP steps = %+v", detail.Steps)
	}
	httpLoop, err := json.Marshal(detail.Steps[1].Loop)
	if err != nil {
		t.Fatal(err)
	}
	wantHTTP := `{"max_iterations":3,"steps":[{"name":"work","agents":[]},{"name":"finish","agents":[]}]}`
	if string(httpLoop) != wantHTTP {
		t.Fatalf("HTTP loop block = %s, want %s", httpLoop, wantHTTP)
	}
}

// 2. While the job is queued and no step has started, the loop entry keeps its
// block and children, with the state buildMCPSteps computes for it.
func TestMCPGetJobShowsLoopStepWhileQueued(t *testing.T) {
	f := newFixture(t)
	f.useMCPLoopFactory()
	ticket := f.createLoopJob(t, "loop-queued", "default")
	run, err := f.store.QueueRun(t.Context(), ticket.ID, protocol.StepsHarness)
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != tickets.RunQueued {
		t.Fatalf("run status = %q, want queued", run.Status)
	}

	steps := f.mcpJobSteps(t, ticket.ID)
	loop, ok := findStep(steps, "rev")
	if !ok {
		t.Fatalf("steps = %v, want a rev loop entry", stepNames(steps))
	}
	if loop.Loop == nil || loop.Loop.MaxIterations != 3 || len(loop.Loop.Steps) != 2 {
		t.Fatalf("queued loop entry = %+v", loop)
	}
	for _, child := range loop.Loop.Steps {
		if child.State != loop.State {
			t.Fatalf("loop child %q state = %q, want the loop's %q", child.Name, child.State, loop.State)
		}
	}
	if loop.State != "pending" {
		t.Fatalf("queued loop state = %q, want pending", loop.State)
	}
}

// 3. Once an iteration has run, the loop entry is replaced by its executed
// step paths and carries no loop block, so nothing is listed twice.
func TestMCPGetJobReplacesLoopWithExecutedStepPaths(t *testing.T) {
	f := newFixture(t)
	f.useMCPLoopFactory()
	ticket, runID := f.startJobRun(t, "loop-ran", "default")
	f.github.SetBranchPR("machinist/"+ticket.ID, 7, "OPEN", false)

	completion := protocol.Completion{
		State: tickets.RunSucceeded,
		Stages: []protocol.StageResult{
			{Name: "checkout", Kind: "step", State: tickets.RunSucceeded},
			{Name: "rev#1:work", Kind: "step", State: tickets.RunSucceeded, DurationMillis: 400},
			{Name: "rev#1:finish", Kind: "step", State: tickets.RunSucceeded, DurationMillis: 300},
		},
	}
	if resp, body := f.call(t, http.MethodPost, "/api/v1/runs/"+runID+"/complete", f.token, completion); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("complete = %d: %s", resp.StatusCode, body)
	}

	steps := f.mcpJobSteps(t, ticket.ID)
	got := stepNames(steps)
	want := []string{"checkout", "rev#1:work", "rev#1:finish", "publish"}
	if !slices.Equal(got, want) {
		t.Fatalf("steps = %v, want %v", got, want)
	}
	if _, ok := findStep(steps, "rev"); ok {
		t.Fatalf("bare loop entry still present: %v", got)
	}
	raw, err := json.Marshal(steps)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"loop"`) {
		t.Fatalf("executed loop still carries a loop block: %s", raw)
	}
	if path, ok := findStep(steps, "rev#1:work"); !ok || path.State != tickets.RunSucceeded || path.DurationMillis != 400 {
		t.Fatalf("executed path step = %+v", path)
	}
}

// 4. A run that failed before the loop skips the loop entry and its planned
// children.
func TestMCPGetJobSkipsLoopAndChildrenWhenEarlierStepFailed(t *testing.T) {
	f := newFixture(t)
	f.useMCPLoopFactory()
	ticket, runID := f.startJobRun(t, "loop-failed", "default")

	completion := protocol.Completion{
		State: tickets.RunFailed,
		Stages: []protocol.StageResult{
			{Name: "checkout", Kind: "step", State: "failed", Error: "clone failed"},
		},
	}
	if resp, body := f.call(t, http.MethodPost, "/api/v1/runs/"+runID+"/complete", f.token, completion); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("complete = %d: %s", resp.StatusCode, body)
	}

	steps := f.mcpJobSteps(t, ticket.ID)
	loop, ok := findStep(steps, "rev")
	if !ok {
		t.Fatalf("steps = %v, want a skipped rev loop entry", stepNames(steps))
	}
	if loop.State != "skipped" {
		t.Fatalf("loop state = %q, want skipped", loop.State)
	}
	if loop.Loop == nil || len(loop.Loop.Steps) != 2 {
		t.Fatalf("skipped loop entry = %+v", loop)
	}
	for _, child := range loop.Loop.Steps {
		if child.State != "skipped" {
			t.Fatalf("loop child %q state = %q, want skipped", child.Name, child.State)
		}
	}
	if publish, ok := findStep(steps, "publish"); !ok || publish.State != "skipped" {
		t.Fatalf("publish step = %+v", publish)
	}
}

// 5. A loop child that is itself a loop carries its own nested loop block.
func TestMCPGetJobShowsNestedLoopBlocks(t *testing.T) {
	f := newFixture(t)
	f.useMCPLoopFactory()
	ticket := f.createLoopJob(t, "loop-nested", "nested")

	steps := f.mcpJobSteps(t, ticket.ID)
	outer, ok := findStep(steps, "rev")
	if !ok || outer.Loop == nil || outer.Loop.MaxIterations != 2 || len(outer.Loop.Steps) != 2 {
		t.Fatalf("outer loop = %+v", outer)
	}
	inner, ok := findStep(outer.Loop.Steps, "inner")
	if !ok {
		t.Fatalf("outer children = %v", stepNames(outer.Loop.Steps))
	}
	if inner.Loop == nil || inner.Loop.MaxIterations != 4 || len(inner.Loop.Steps) != 2 {
		t.Fatalf("nested loop = %+v", inner)
	}
	if inner.Loop.Steps[0].Name != "review" || inner.Loop.Steps[1].Name != "check" {
		t.Fatalf("nested children = %v", stepNames(inner.Loop.Steps))
	}
	for _, child := range inner.Loop.Steps {
		if child.State != "pending" {
			t.Fatalf("nested child %q state = %q, want pending", child.Name, child.State)
		}
	}

	raw, err := json.Marshal(steps)
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"name":"rev","state":"pending","loop":{"max_iterations":2,"steps":[{"name":"work","state":"pending"},{"name":"inner","state":"pending","loop":{"max_iterations":4,"steps":[{"name":"review","state":"pending"},{"name":"check","state":"pending"}]}}]}}]`
	if string(raw) != want {
		t.Fatalf("nested loop JSON = %s\nwant           = %s", raw, want)
	}
}

// 6. A pipeline without loop steps gains no loop key anywhere.
func TestMCPGetJobHasNoLoopBlockForNonLoopPipeline(t *testing.T) {
	f := newFixture(t)
	f.connect(t)
	ticket, runID := f.startJobRun(t, "no-loop", "default")
	f.github.SetBranchPR("machinist/"+ticket.ID, 8, "OPEN", false)
	completion := protocol.Completion{
		State: tickets.RunSucceeded,
		Stages: []protocol.StageResult{
			{Name: "work", Kind: "step", State: tickets.RunSucceeded},
		},
	}
	if resp, body := f.call(t, http.MethodPost, "/api/v1/runs/"+runID+"/complete", f.token, completion); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("complete = %d: %s", resp.StatusCode, body)
	}

	steps := f.mcpJobSteps(t, ticket.ID)
	if len(steps) != 1 || steps[0].Name != "work" || steps[0].Loop != nil {
		t.Fatalf("steps = %+v", steps)
	}
	raw, err := json.Marshal(steps)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "loop") {
		t.Fatalf("non-loop pipeline steps carry a loop key: %s", raw)
	}
}

// 7. run_job and get_job share mcpJobDetail, so both report the same loop shape.
func TestMCPRunJobAndGetJobAgreeOnLoopShape(t *testing.T) {
	f := newFixture(t)
	f.useMCPLoopFactory()
	f.connect(t)

	ran := decodeMCPToolJSON[mcpRunJobResult](t, f.mcpTool(t, f.token, "run_job", map[string]any{
		"repo":   "owner/repo",
		"prompt": "Review this in a loop",
		"key":    "loop-run-job",
		"preset": "default",
	}))
	if !ran.Created || len(ran.Steps) != 3 {
		t.Fatalf("run_job result = %+v", ran)
	}
	looked := decodeMCPToolJSON[mcpJobDetail](t, f.mcpTool(t, f.token, "get_job", map[string]any{"id": ran.ID}))

	ranRaw, err := json.Marshal(ran.Steps)
	if err != nil {
		t.Fatal(err)
	}
	lookedRaw, err := json.Marshal(looked.Steps)
	if err != nil {
		t.Fatal(err)
	}
	if string(ranRaw) != string(lookedRaw) {
		t.Fatalf("run_job steps = %s\nget_job steps = %s", ranRaw, lookedRaw)
	}
	loop, ok := findStep(ran.Steps, "rev")
	if !ok || loop.Loop == nil || loop.Loop.MaxIterations != 3 || len(loop.Loop.Steps) != 2 {
		t.Fatalf("run_job loop step = %+v", loop)
	}
}
