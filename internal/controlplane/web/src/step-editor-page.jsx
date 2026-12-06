import React, { useCallback, useEffect, useState } from "react";
import { Plus, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ErrorBanner } from "@/components/ui/error-banner";
import { api, SignedOutError } from "./api.js";
import { applyStepEdits, KNOWN_HARNESSES, moveStep, stepEditorState, STEP_KINDS, stepKind, updateStep } from "./pipelines.js";

// CHILD_KINDS are the step kinds a loop child may be: a child never loops.
const CHILD_KINDS = ["shell", "agent", "gate", "trigger"];

// StepEditorPage edits every field of one step of one pipeline, the way the
// factory YAML would be written by hand: pick the step kind (shell, agent,
// gate, trigger — mutually exclusive) and fill its fields. Edits write
// through into the pipeline document; Save PUTs it like the Pipelines tab.
export function StepEditorPage({ role = "admin", onSignedOut, initialPipeline = "", initialStep = "" }) {
  const canEdit = role !== "viewer";
  const [pipelines, setPipelines] = useState(null);
  const [selected, setSelected] = useState("");
  const [doc, setDoc] = useState(null);
  const [stepIndex, setStepIndex] = useState(null);
  const [form, setForm] = useState(null);
  const [formKey, setFormKey] = useState("");
  const [dirty, setDirty] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [agents, setAgents] = useState([]);

  const loadList = useCallback(async () => {
    try {
      const payload = await api("/api/v1/pipelines");
      setPipelines(payload.pipelines || []);
      setError("");
    } catch (failure) {
      if (failure instanceof SignedOutError) { onSignedOut?.(); return; }
      setError(failure.message);
    }
  }, [onSignedOut]);

  useEffect(() => { loadList(); }, [loadList]);
  useEffect(() => {
    if (!canEdit) return;
    api("/api/v1/agents").then(payload => setAgents(payload.agents || [])).catch(() => {});
  }, [canEdit]);

  const openPipeline = useCallback(async (name, step) => {
    setError("");
    setBusy(true);
    try {
      const payload = await api(`/api/v1/pipelines/${encodeURIComponent(name)}/source`);
      const steps = payload.pipeline.steps || [];
      const wanted = Number.parseInt(step, 10);
      setSelected(name);
      setDoc(payload.pipeline);
      setStepIndex(steps.length ? Math.max(0, Math.min(Number.isNaN(wanted) ? 0 : wanted, steps.length - 1)) : null);
      setDirty(false);
      setForm(null);
      setFormKey("");
    } catch (failure) {
      if (failure instanceof SignedOutError) { onSignedOut?.(); return; }
      setError(failure.message);
    } finally {
      setBusy(false);
    }
  }, [onSignedOut]);

  // Open the pipeline (and step) the address asks for, or the first pipeline.
  useEffect(() => {
    if (!pipelines || selected) return;
    const wanted = pipelines.some(pipeline => pipeline.name === initialPipeline) ? initialPipeline : pipelines[0]?.name;
    if (wanted) openPipeline(wanted, initialStep);
  }, [pipelines, selected, initialPipeline, initialStep, openPipeline]);

  // Rebuild the form when the selected step changes — not on every write
  // through, which would reset rows mid-typing.
  useEffect(() => {
    if (!doc || stepIndex === null || !doc.steps[stepIndex]) return;
    const key = `${selected}:${stepIndex}`;
    if (key === formKey) return;
    setForm(stepEditorState(doc.steps[stepIndex]));
    setFormKey(key);
  }, [doc, stepIndex, selected, formKey]);

  const step = doc?.steps?.[stepIndex];

  function editForm(patch) {
    if (!doc || stepIndex === null || !form) return;
    const nextForm = { ...form, ...patch };
    setForm(nextForm);
    const nextStep = applyStepEdits(doc.steps[stepIndex], nextForm);
    setDoc(current => ({ ...current, steps: updateStep(current.steps, stepIndex, nextStep) }));
    setDirty(true);
  }

  function changeKind(kind) {
    const patch = { kind };
    if (kind === "gate" && !form.gate) patch.gate = { message: "", timeout: "", details: "" };
    if (kind === "trigger" && !form.trigger) patch.trigger = { preset: "", vars: [] };
    if (kind === "loop" && !form.loop) patch.loop = { max_iterations: "", break_when: { file: "", key: "", value: "" }, on_exhaust: "fail", children: [] };
    editForm(patch);
  }

  function editChild(index, patch) {
    editForm({ loop: { ...form.loop, children: form.loop.children.map((child, position) => position === index ? { ...child, ...patch } : child) } });
  }

  function changeChildKind(index, kind) {
    const child = form.loop.children[index];
    const patch = { kind };
    if (kind === "gate" && !child.gate) patch.gate = { message: "", timeout: "", details: "" };
    if (kind === "trigger" && !child.trigger) patch.trigger = { preset: "", vars: [] };
    editChild(index, patch);
  }

  function editVarRow(index, field, value) {
    editForm({ trigger: { ...form.trigger, vars: form.trigger.vars.map((row, position) => position === index ? { ...row, [field]: value } : row) } });
  }

  async function save() {
    setBusy(true);
    setError("");
    try {
      await api(`/api/v1/pipelines/${encodeURIComponent(selected)}`, { method: "PUT", body: { pipeline: doc } });
      setDirty(false);
      await loadList();
    } catch (failure) {
      if (failure instanceof SignedOutError) { onSignedOut?.(); return; }
      setError(failure.message);
    } finally {
      setBusy(false);
    }
  }

  return <div className="page step-editor-page">
    <header className="page-head">
      <div className="page-head-main">
        <h1>Step editor</h1>
        <p className="page-sub">Edit every field of a pipeline step, like writing its YAML by hand. Saving writes the pipeline file and reloads the control plane.</p>
      </div>
    </header>

    <ErrorBanner message={error} onRetry={error ? loadList : undefined} />

    <div className="step-editor-controls">
      <label>Pipeline
        <select aria-label="Pipeline" value={selected} disabled={!canEdit || busy}
          onChange={event => openPipeline(event.target.value, String(stepIndex ?? 0))}>
          {(pipelines || []).map(pipeline => <option key={pipeline.name} value={pipeline.name}>{pipeline.name}</option>)}
        </select>
      </label>
      <label>Step
        <select aria-label="Step" value={stepIndex ?? ""} disabled={!doc || !doc.steps.length}
          onChange={event => setStepIndex(Number(event.target.value))}>
          {(doc?.steps || []).map((entry, index) => <option key={index} value={index}>{index + 1} · {entry.name} ({stepKind(entry)})</option>)}
        </select>
      </label>
    </div>

    {!doc && <p className="page-note" role="status">Loading pipelines…</p>}
    {doc && !step && <p className="page-note">This pipeline has no steps. Add one in the Pipelines tab first.</p>}

    {doc && step && form && <form className="step-editor-form" onSubmit={event => event.preventDefault()}>
      <fieldset disabled={!canEdit}>
        <legend>Step</legend>
        <div className="step-editor-grid">
          <label>Step kind
            <select aria-label="Step kind" value={form.kind} onChange={event => changeKind(event.target.value)}>
              {STEP_KINDS.map(kind => <option key={kind} value={kind}>{kind}</option>)}
            </select>
          </label>
          <label>Step name
            <input aria-label="Step name" value={form.name} onChange={event => editForm({ name: event.target.value })} />
          </label>
          <label>Before
            <input aria-label="Before" value={form.before} onChange={event => editForm({ before: event.target.value })} />
          </label>
          <label>After
            <input aria-label="After" value={form.after} onChange={event => editForm({ after: event.target.value })} />
          </label>

          {(form.kind === "shell" || form.kind === "agent") && <>
            {form.kind === "shell" && <label className="step-editor-wide">Run (shell command)
              <input aria-label="Run command" value={form.run} onChange={event => editForm({ run: event.target.value })} />
            </label>}
            {form.kind === "agent" && <label>Agent
              <input aria-label="Agent" value={form.agent} list="step-editor-agents" onChange={event => editForm({ agent: event.target.value })} />
              <datalist id="step-editor-agents">
                {agents.map(agent => <option key={agent.name} value={agent.name} />)}
              </datalist>
            </label>}
            <label>Timeout
              <input aria-label="Timeout" value={form.timeout} onChange={event => editForm({ timeout: event.target.value })} />
            </label>
            <label>Idle timeout
              <input aria-label="Idle timeout" value={form.idle_timeout} onChange={event => editForm({ idle_timeout: event.target.value })} />
            </label>
            <label>Harness
              <input aria-label="Harness" value={form.harness} list="step-editor-harnesses" onChange={event => editForm({ harness: event.target.value })} />
              <datalist id="step-editor-harnesses">
                {KNOWN_HARNESSES.map(harness => <option key={harness} value={harness} />)}
              </datalist>
            </label>
            <label>Model
              <input aria-label="Model" value={form.model} onChange={event => editForm({ model: event.target.value })} />
            </label>
          </>}

          {form.kind === "gate" && form.gate && <>
            <label className="step-editor-wide">Gate message
              <input aria-label="Gate message" value={form.gate.message}
                onChange={event => editForm({ gate: { ...form.gate, message: event.target.value } })} />
            </label>
            <label>Gate timeout
              <input aria-label="Gate timeout" value={form.gate.timeout}
                onChange={event => editForm({ gate: { ...form.gate, timeout: event.target.value } })} />
            </label>
            <label>Gate details
              <input aria-label="Gate details" value={form.gate.details}
                onChange={event => editForm({ gate: { ...form.gate, details: event.target.value } })} />
            </label>
          </>}

          {form.kind === "loop" && form.loop && <>
            <label>Max iterations
              <input aria-label="Loop max iterations" value={form.loop.max_iterations}
                onChange={event => editForm({ loop: { ...form.loop, max_iterations: event.target.value } })} />
            </label>
            <label>On exhaust
              <select aria-label="Loop on exhaust" value={form.loop.on_exhaust}
                onChange={event => editForm({ loop: { ...form.loop, on_exhaust: event.target.value } })}>
                <option value="fail">fail</option>
                <option value="continue">continue</option>
              </select>
            </label>
            <label>Break file
              <input aria-label="Loop break file" value={form.loop.break_when.file}
                onChange={event => editForm({ loop: { ...form.loop, break_when: { ...form.loop.break_when, file: event.target.value } } })} />
            </label>
            <label>Break key
              <input aria-label="Loop break key" value={form.loop.break_when.key}
                onChange={event => editForm({ loop: { ...form.loop, break_when: { ...form.loop.break_when, key: event.target.value } } })} />
            </label>
            <label>Break value
              <input aria-label="Loop break value" value={form.loop.break_when.value}
                onChange={event => editForm({ loop: { ...form.loop, break_when: { ...form.loop.break_when, value: event.target.value } } })} />
            </label>
            <div className="step-editor-vars step-editor-wide">
              <span className="step-editor-vars-label">Loop steps</span>
              {form.loop.children.map((child, index) => <div className="step-var-row" key={index}>
                <input aria-label={`Child name ${index + 1}`} placeholder="name" value={child.name}
                  onChange={event => editChild(index, { name: event.target.value })} />
                <select aria-label={`Child kind ${index + 1}`} value={child.kind}
                  onChange={event => changeChildKind(index, event.target.value)}>
                  {CHILD_KINDS.map(kind => <option key={kind} value={kind}>{kind}</option>)}
                </select>
                {child.kind === "shell" && <input aria-label={`Child run ${index + 1}`} placeholder="run" value={child.run}
                  onChange={event => editChild(index, { run: event.target.value })} />}
                {child.kind === "agent" && <input aria-label={`Child agent ${index + 1}`} placeholder="agent" value={child.agent}
                  onChange={event => editChild(index, { agent: event.target.value })} />}
                {child.kind === "gate" && <input aria-label={`Child gate message ${index + 1}`} placeholder="gate message" value={child.gate?.message || ""}
                  onChange={event => editChild(index, { gate: { ...child.gate, message: event.target.value } })} />}
                {child.kind === "trigger" && <input aria-label={`Child trigger preset ${index + 1}`} placeholder="preset" value={child.trigger?.preset || ""}
                  onChange={event => editChild(index, { trigger: { ...child.trigger, preset: event.target.value } })} />}
                <Button type="button" variant="ghost" size="icon" aria-label={`Move child up ${index + 1}`}
                  onClick={() => editForm({ loop: { ...form.loop, children: moveStep(form.loop.children, index, index - 1) } })}>
                  ↑
                </Button>
                <Button type="button" variant="ghost" size="icon" aria-label={`Move child down ${index + 1}`}
                  onClick={() => editForm({ loop: { ...form.loop, children: moveStep(form.loop.children, index, index + 1) } })}>
                  ↓
                </Button>
                <Button type="button" variant="ghost" size="icon" aria-label={`Remove child ${index + 1}`}
                  onClick={() => editForm({ loop: { ...form.loop, children: form.loop.children.filter((_, position) => position !== index) } })}>
                  <Trash2 className="size-3.5" aria-hidden="true" />
                </Button>
              </div>)}
              <Button type="button" variant="outline" size="sm"
                onClick={() => editForm({ loop: { ...form.loop, children: [...form.loop.children, stepEditorState({})] } })}>
                <Plus className="size-3.5" aria-hidden="true" />Add child step
              </Button>
            </div>
          </>}

          {form.kind === "trigger" && form.trigger && <>
            <label>Trigger preset
              <input aria-label="Trigger preset" value={form.trigger.preset}
                onChange={event => editForm({ trigger: { ...form.trigger, preset: event.target.value } })} />
            </label>
            <div className="step-editor-vars step-editor-wide">
              <span className="step-editor-vars-label">Trigger vars</span>
              {form.trigger.vars.map((row, index) => <div className="step-var-row" key={index}>
                <input aria-label={`Variable name ${index + 1}`} placeholder="name" value={row.key}
                  onChange={event => editVarRow(index, "key", event.target.value)} />
                <input aria-label={`Variable value ${index + 1}`} placeholder="value" value={row.value}
                  onChange={event => editVarRow(index, "value", event.target.value)} />
                <Button type="button" variant="ghost" size="icon" aria-label={`Remove variable ${index + 1}`}
                  onClick={() => editForm({ trigger: { ...form.trigger, vars: form.trigger.vars.filter((_, position) => position !== index) } })}>
                  <Trash2 className="size-3.5" aria-hidden="true" />
                </Button>
              </div>)}
              <Button type="button" variant="outline" size="sm"
                onClick={() => editForm({ trigger: { ...form.trigger, vars: [...form.trigger.vars, { key: "", value: "" }] } })}>
                <Plus className="size-3.5" aria-hidden="true" />Add variable
              </Button>
            </div>
          </>}
        </div>
        <p className="page-note">
          {form.kind === "gate" && "A gate step holds the approval message only — no run, agent, timeout, harness or model."}
          {form.kind === "trigger" && "A trigger step starts another pipeline or preset; vars are strings passed to it. No run, agent, timeout, harness or model."}
          {form.kind === "shell" && "A shell step runs a command in the job workspace."}
          {form.kind === "agent" && "An agent step runs one of the factory agents; harness must be pi, claude, codex or agy."}
          {form.kind === "loop" && "A loop step repeats its child steps up to max_iterations times, ending early when the break control file's JSON key equals the value; on exhaust fails the job or continues. Children may not loop."}
          {" "}Before/after order steps and only apply in pipelines using extends. The factory validates on Save.
        </p>
      </fieldset>

      {canEdit && <div className="pipeline-save-row">
        <Button type="button" disabled={busy || !dirty} onClick={save}>{dirty ? "Save" : "Saved"}</Button>
        {dirty && <span className="page-note" role="status">Unsaved changes</span>}
      </div>}
    </form>}
  </div>;
}