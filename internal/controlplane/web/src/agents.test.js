import test from "node:test";
import assert from "node:assert/strict";
import { agentSummary, agentTitle, harnessLabel, harnessList, labelList, pipelineAgents, waitingForJob, waitingForRunner } from "./agents.js";

test("an agent is summed up by its model, or its harness's default", () => {
  assert.equal(agentSummary({ name: "review", harness: "agy", model: "gemini-4-neon-high" }), "gemini-4-neon-high");
  assert.equal(agentSummary({ name: "implement", harness: "claude" }), "Claude Code default");
  assert.equal(harnessLabel("mystery"), "mystery");
  assert.equal(agentTitle({ name: "review", harness: "codex" }), "Agent review, on Codex, model the harness default");
});

test("a pipeline's agents are listed once each, in the order steps run them", () => {
  const review = { name: "review", harness: "agy", model: "gemini-4-neon-high" };
  const revise = { name: "revise", harness: "claude" };
  const pipeline = { steps: [{ name: "checkout", agents: [] }, { name: "review", agents: [review] }, { name: "revise", agents: [revise, review] }] };
  assert.deepEqual(pipelineAgents(pipeline), [review, revise]);
  assert.deepEqual(pipelineAgents(undefined), []);
});

test("a queued job says which harnesses and labels it waits for", () => {
  assert.equal(harnessList([]), "");
  assert.equal(harnessList(["codex"]), "Codex");
  assert.equal(harnessList(["agy", "claude", "codex"]), "Antigravity, Claude Code and Codex");
  assert.equal(labelList([]), "");
  assert.equal(labelList(["macos"]), "label macos");
  assert.equal(labelList(["arm64", "gpu", "macos"]), "labels arm64, gpu and macos");
  assert.equal(waitingForRunner(), "Waiting for a runner");
  assert.equal(waitingForRunner(["codex"]), "Waiting for a runner with Codex");
  assert.equal(waitingForRunner([], ["macos"]), "Waiting for a runner with label macos");
  assert.equal(waitingForRunner(["codex"], ["arm64", "macos"]), "Waiting for a runner with Codex and labels arm64 and macos");
});

test("a job blocked by a dependency says which job it waits for, and for what", () => {
  assert.equal(waitingForJob(), "", "a job with no dependency waits for nothing");
  assert.equal(waitingForJob({ id: "t_dep", landed: true, title: "Deploy the release", pr_state: "merged" }), "", "a landed dependency is no wait");
  assert.equal(waitingForJob({ id: "t_dep", landed: false, title: "Deploy the release", state: "pr_ready", pr_state: "open" }), "Waiting for Deploy the release to merge");
  assert.equal(waitingForJob({ id: "t_dep", landed: false, state: "working" }), "Waiting for t_dep to finish", "a dependency with no pull request yet has to finish first");
});
