package controlplane

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/owainlewis/machinist/internal/factory"
	"go.yaml.in/yaml/v3"
)

func getPipelineSource(t *testing.T, rf *reloadFixture, name string) map[string]any {
	t.Helper()
	resp, body := rf.call(t, http.MethodGet, "/api/v1/pipelines/"+name+"/source", rf.token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET source %q status = %d: %s", name, resp.StatusCode, body)
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatal(err)
	}
	return payload
}

func TestPipelineSourceRoundTrip(t *testing.T) {
	rf := newReloadFixture(t)

	// Create a pipeline with a gate and an on_merge edge.
	create := map[string]any{
		"name": "review-flow",
		"pipeline": map[string]any{
			"description": "Implement, gate, publish.",
			"timeout":     "45m",
			"steps": []map[string]any{
				{"name": "checkout", "run": "checkout.sh"},
				{"name": "implement", "agent": "implement"},
				{"name": "approval", "gate": map[string]any{"message": "Ship it?"}},
				{"name": "publish", "run": "publish.sh"},
			},
			"on_merge": []map[string]any{{"preset": "legacy"}},
		},
	}
	resp, body := rf.call(t, http.MethodPost, "/api/v1/pipelines", rf.token, create)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/v1/pipelines status = %d: %s", resp.StatusCode, body)
	}
	path := filepath.Join(rf.factoryDir, "pipelines", "review-flow.yaml")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("pipeline file was not written: %v", err)
	}

	// The live plane knows about it without a manual reload.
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
	found := false
	for _, pipeline := range listed.Pipelines {
		if pipeline.Name == "review-flow" {
			found = true
			if len(pipeline.Steps) != 4 {
				t.Fatalf("review-flow steps = %+v", pipeline.Steps)
			}
		}
	}
	if !found {
		t.Fatal("review-flow missing from GET /api/v1/pipelines")
	}

	// Reuse a step from another pipeline: read legacy's source, append its
	// step, and save.
	legacy := getPipelineSource(t, rf, "legacy")
	legacyPipeline, ok := legacy["pipeline"].(map[string]any)
	if !ok {
		t.Fatalf("legacy source = %+v", legacy)
	}
	legacySteps := legacyPipeline["steps"].([]any)

	current := getPipelineSource(t, rf, "review-flow")
	pipeline := current["pipeline"].(map[string]any)
	steps := append(pipeline["steps"].([]any), legacySteps[0])
	pipeline["steps"] = steps
	resp, body = rf.call(t, http.MethodPut, "/api/v1/pipelines/review-flow", rf.token, map[string]any{"pipeline": pipeline})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT status = %d: %s", resp.StatusCode, body)
	}
	updated := getPipelineSource(t, rf, "review-flow")
	updatedSteps := updated["pipeline"].(map[string]any)["steps"].([]any)
	if len(updatedSteps) != 5 {
		t.Fatalf("steps after reuse = %+v", updatedSteps)
	}
	step := updatedSteps[4].(map[string]any)
	if step["name"] != "legacy-step" || step["run"] != "echo legacy-run" {
		t.Fatalf("reused step = %+v", step)
	}

	// A bad edit is rejected and leaves the file untouched.
	pipeline["steps"] = updatedSteps
	pipeline["timeout"] = "not-a-duration"
	resp, _ = rf.call(t, http.MethodPut, "/api/v1/pipelines/review-flow", rf.token, map[string]any{"pipeline": pipeline})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad duration PUT status = %d", resp.StatusCode)
	}
	after := getPipelineSource(t, rf, "review-flow")
	if got := after["pipeline"].(map[string]any)["timeout"]; got != "45m" {
		t.Fatalf("file changed after rejected edit: timeout = %v", got)
	}

	// The default pipeline cannot be deleted, and the file stays.
	resp, _ = rf.call(t, http.MethodDelete, "/api/v1/pipelines/default", rf.token, nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("DELETE default status = %d", resp.StatusCode)
	}
	if _, err := os.Stat(filepath.Join(rf.factoryDir, "presets", "default.yaml")); err != nil {
		t.Fatalf("default.yaml was removed: %v", err)
	}

	// Deleting the new pipeline works.
	resp, _ = rf.call(t, http.MethodDelete, "/api/v1/pipelines/review-flow", rf.token, nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE review-flow status = %d", resp.StatusCode)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("pipeline file still exists: %v", err)
	}
}

// pipelineContent is a pipeline file with an optional pull_request key.
func pipelineContent(name string, pullRequest string) string {
	content := "description: " + name + " pipeline.\n"
	if pullRequest != "" {
		content += "pull_request: " + pullRequest + "\n"
	}
	return content + "steps:\n  - name: work\n    run: echo work\n"
}

func TestPipelineSourcePreservesPullRequest(t *testing.T) {
	rf := newReloadFixture(t)
	readFile := func(name string) string {
		body, err := os.ReadFile(filepath.Join(rf.factoryDir, "pipelines", name+".yaml"))
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}

	t.Run("GET reports pull_request false", func(t *testing.T) {
		writeFile(t, filepath.Join(rf.factoryDir, "pipelines", "no-pr.yaml"), pipelineContent("no-pr", "false"))
		source := getPipelineSource(t, rf, "no-pr")
		pipeline, ok := source["pipeline"].(map[string]any)
		if !ok {
			t.Fatalf("no-pr source = %+v", source)
		}
		if pipeline["pull_request"] != false {
			t.Fatalf("pull_request = %v, want false (pipeline = %+v)", pipeline["pull_request"], pipeline)
		}
	})

	t.Run("PUT keeps pull_request false on disk", func(t *testing.T) {
		writeFile(t, filepath.Join(rf.factoryDir, "pipelines", "no-pr.yaml"), pipelineContent("no-pr", "false"))
		source := getPipelineSource(t, rf, "no-pr")
		resp, body := rf.call(t, http.MethodPut, "/api/v1/pipelines/no-pr", rf.token, map[string]any{"pipeline": source["pipeline"]})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("PUT no-pr status = %d: %s", resp.StatusCode, body)
		}
		if !strings.Contains(readFile("no-pr"), "pull_request: false") {
			t.Fatalf("no-pr.yaml after PUT = %q", readFile("no-pr"))
		}
		// writePipelineFile live-reloads, so a dropped key would show up here.
		loaded, err := factory.Load(rf.factoryDir)
		if err != nil {
			t.Fatal(err)
		}
		preset, ok := loaded.Presets["no-pr"]
		if !ok {
			t.Fatal("no-pr missing from the loaded factory")
		}
		if !preset.NoPullRequest {
			t.Fatalf("no-pr NoPullRequest = false after round trip")
		}
	})

	t.Run("pull_request true survives the round trip", func(t *testing.T) {
		writeFile(t, filepath.Join(rf.factoryDir, "pipelines", "pr.yaml"), pipelineContent("pr", "true"))
		source := getPipelineSource(t, rf, "pr")
		pipeline := source["pipeline"].(map[string]any)
		if pipeline["pull_request"] != true {
			t.Fatalf("pull_request = %v, want true", pipeline["pull_request"])
		}
		resp, body := rf.call(t, http.MethodPut, "/api/v1/pipelines/pr", rf.token, map[string]any{"pipeline": pipeline})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("PUT pr status = %d: %s", resp.StatusCode, body)
		}
		if !strings.Contains(readFile("pr"), "pull_request: true") {
			t.Fatalf("pr.yaml after PUT = %q", readFile("pr"))
		}
	})

	t.Run("a pipeline without pull_request gains none", func(t *testing.T) {
		writeFile(t, filepath.Join(rf.factoryDir, "pipelines", "plain.yaml"), pipelineContent("plain", ""))
		source := getPipelineSource(t, rf, "plain")
		resp, body := rf.call(t, http.MethodPut, "/api/v1/pipelines/plain", rf.token, map[string]any{"pipeline": source["pipeline"]})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("PUT plain status = %d: %s", resp.StatusCode, body)
		}
		if strings.Contains(readFile("plain"), "pull_request") {
			t.Fatalf("plain.yaml gained a pull_request key: %q", readFile("plain"))
		}
	})

	t.Run("POST writes pull_request into the new file", func(t *testing.T) {
		resp, body := rf.call(t, http.MethodPost, "/api/v1/pipelines", rf.token, map[string]any{
			"name": "posted-no-pr",
			"pipeline": map[string]any{
				"description":  "Posted without a pull request.",
				"pull_request": false,
				"steps":        []any{map[string]any{"name": "work", "run": "echo work"}},
			},
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("POST status = %d: %s", resp.StatusCode, body)
		}
		if !strings.Contains(readFile("posted-no-pr"), "pull_request: false") {
			t.Fatalf("posted-no-pr.yaml = %q", readFile("posted-no-pr"))
		}
	})
}

// TestPipelineSourceRoundTripKeepsEveryFactoryKey guards the invariant that
// pipelineSource covers every key the factory parser accepts.
func TestPipelineSourceRoundTripKeepsEveryFactoryKey(t *testing.T) {
	rf := newReloadFixture(t)
	const name = "all-keys"
	writeFile(t, filepath.Join(rf.factoryDir, "pipelines", name+".yaml"), `description: Every key the factory accepts.
timeout: 30m
harness: claude
model: sonnet
runs_on:
  - gpu
inputs:
  branch:
    description: Branch to work on.
    default: main
on_merge:
  - preset: legacy
pull_request: false
steps:
  - name: work
    run: echo work
    timeout: 5m
    idle_timeout: 2m
`)
	source := getPipelineSource(t, rf, name)
	resp, body := rf.call(t, http.MethodPut, "/api/v1/pipelines/"+name, rf.token, map[string]any{"pipeline": source["pipeline"]})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT %s status = %d: %s", name, resp.StatusCode, body)
	}
	disk, err := os.ReadFile(filepath.Join(rf.factoryDir, "pipelines", name+".yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var written map[string]any
	if err := yaml.Unmarshal(disk, &written); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"description", "timeout", "harness", "model", "runs_on", "inputs", "on_merge", "pull_request", "steps"} {
		if _, ok := written[key]; !ok {
			t.Fatalf("%s dropped by the round trip: %q", key, disk)
		}
	}
	steps, ok := written["steps"].([]any)
	if !ok || len(steps) != 1 {
		t.Fatalf("steps = %v", written["steps"])
	}
	step, ok := steps[0].(map[string]any)
	if !ok {
		t.Fatalf("step = %v", steps[0])
	}
	for _, key := range []string{"name", "run", "timeout", "idle_timeout"} {
		if _, ok := step[key]; !ok {
			t.Fatalf("step %s dropped by the round trip: %q", key, disk)
		}
	}
}

func TestPipelineCreateValidation(t *testing.T) {
	rf := newReloadFixture(t)

	for name, body := range map[string]any{
		"Bad Name":  map[string]any{"name": "Bad Name", "pipeline": map[string]any{"steps": []any{map[string]any{"name": "work", "run": "true"}}}},
		"no steps":  map[string]any{"name": "empty", "pipeline": map[string]any{"steps": []any{}}},
		"duplicate": map[string]any{"name": "default", "pipeline": map[string]any{"steps": []any{map[string]any{"name": "work", "run": "true"}}}},
	} {
		resp, _ := rf.call(t, http.MethodPost, "/api/v1/pipelines", rf.token, body)
		if resp.StatusCode == http.StatusCreated {
			t.Fatalf("%s: create succeeded, want rejection", name)
		}
	}
}
