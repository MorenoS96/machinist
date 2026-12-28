package engine

import (
	"testing"
	"time"

	"github.com/owainlewis/machinist/internal/factory"
	"github.com/owainlewis/machinist/internal/tickets"
)

func newDepTicket(t *testing.T, e *Engine, dependsOn string) tickets.Ticket {
	t.Helper()
	ticket, _, err := e.Store.CreateTicket(t.Context(), tickets.NewTicket{
		Source: "api", Repo: "owner/repo", Title: "Title", Body: "THE REQUEST",
		Agent: "default", CreatedBy: "alice", SourceKey: "key:" + t.Name() + ":child:" + dependsOn, DependsOn: dependsOn,
	})
	if err != nil {
		t.Fatal(err)
	}
	// CreateTicket is idempotent on the source key: a colliding key would hand
	// back a different ticket and the assertions below would pass vacuously.
	if ticket.DependsOn != dependsOn {
		t.Fatalf("child %s depends_on = %q, want %q", ticket.ID, ticket.DependsOn, dependsOn)
	}
	return ticket
}

// DependencyLanded is the one rule that decides whether a job may start: the
// job it waits for must be done, and its pull request merged if it had one.
// Assign uses it; the job-detail API reports it so a person can see why a job
// is still queued.
func TestDependencyLanded(t *testing.T) {
	e := newEngine(t)
	landed := func(child tickets.Ticket) bool {
		t.Helper()
		return e.DependencyLanded(t.Context(), child)
	}

	if !landed(newTicket(t, e, "api")) {
		t.Fatal("a job with no dependency is not waiting on anything")
	}

	dep, _, err := e.Store.CreateTicket(t.Context(), tickets.NewTicket{Source: "api", Repo: "owner/repo", Title: "Dep", Body: "REQ", Agent: "default", CreatedBy: "alice", SourceKey: "key:" + t.Name() + ":dep"})
	if err != nil {
		t.Fatal(err)
	}
	child := newDepTicket(t, e, dep.ID)
	if landed(child) {
		t.Fatalf("child landed while the dependency is still %s", ticketOf(t, e, dep.ID).State)
	}

	// The dependency is done, but its pull request has not merged.
	if _, _, err := e.Store.Apply(t.Context(), dep.ID, tickets.StateWorking, tickets.Transition{State: tickets.StatePRReady, PRNumber: 42}); err != nil {
		t.Fatal(err)
	}
	if got := ticketOf(t, e, dep.ID); got.State != tickets.StatePRReady || got.PRState != tickets.PROpen {
		t.Fatalf("dependency = %+v", got)
	}
	if landed(child) {
		t.Fatal("a dependency that is only pr_ready has not landed")
	}
	if _, _, err := e.Store.Apply(t.Context(), dep.ID, tickets.StatePRReady, tickets.Transition{State: tickets.StateDone}); err != nil {
		t.Fatal(err)
	}
	if got := ticketOf(t, e, dep.ID); got.State != tickets.StateDone || got.PRState != tickets.PROpen {
		t.Fatalf("dependency = %+v", got)
	}
	if landed(child) {
		t.Fatal("a dependency done with its pull request still open has not landed")
	}

	// The pull request merges.
	merged := time.Date(2026, 11, 20, 10, 30, 0, 0, time.UTC)
	if _, _, err := e.Store.Apply(t.Context(), dep.ID, tickets.StateDone, tickets.Transition{State: tickets.StateDone, MergedAt: &merged}); err != nil {
		t.Fatal(err)
	}
	if got := ticketOf(t, e, dep.ID); got.State != tickets.StateDone || got.PRState != tickets.PRMerged {
		t.Fatalf("dependency = %+v", got)
	}
	if !landed(child) {
		t.Fatal("a dependency done with its pull request merged has landed")
	}

	// A dependency that ends done without ever opening a pull request, as every
	// pipeline with pull_request: false does, has landed.
	bare, _, err := e.Store.CreateTicket(t.Context(), tickets.NewTicket{Source: "api", Repo: "owner/repo", Title: "Dep without a PR", Body: "REQ", Agent: "default", CreatedBy: "alice", SourceKey: "key:" + t.Name() + ":bare"})
	if err != nil {
		t.Fatal(err)
	}
	noPRChild := newDepTicket(t, e, bare.ID)
	if _, _, err := e.Store.Apply(t.Context(), bare.ID, tickets.StateWorking, tickets.Transition{State: tickets.StateDone}); err != nil {
		t.Fatal(err)
	}
	if !landed(noPRChild) {
		t.Fatalf("dependency %+v landed = false, want true for a done job with no pull request", bare)
	}

	// A dependency that does not exist does not block.
	if !landed(newDepTicket(t, e, "t_nonexistent")) {
		t.Fatal("a dependency that cannot be found should not keep the job queued")
	}
}

func TestAJobWaitsForItsDependencyToMerge(t *testing.T) {
	e := newEngine(t)
	github := &githubPRs{pr: PR{Number: 42}}
	e.FindPR = github.find
	dep := newTicket(t, e, "api")
	child := newDepTicket(t, e, dep.ID)

	// The dependency is claimed and runs; the child stays queued.
	if err := e.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	request, err := e.Assign(t.Context(), "runner-1", []string{"steps"}, nil, false)
	if err != nil || request == nil || request.TicketID != dep.ID {
		t.Fatalf("request = %v, err = %v; want the dependency claimed first", request, err)
	}
	if err := e.Complete(t.Context(), request.RunID, succeed("pr_ready", "Opened")); err != nil {
		t.Fatal(err)
	}
	if err := e.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	if request, err = e.Assign(t.Context(), "runner-1", []string{"steps"}, nil, false); err != nil || request != nil {
		t.Fatalf("request = %v, err = %v; want the child blocked while its dependency's PR is open", request, err)
	}

	// The dependency's PR merges, and the child becomes claimable.
	github.pr = PR{Number: 42, Merged: true, ChangedAt: time.Date(2026, 11, 20, 10, 30, 0, 0, time.UTC)}
	if err := e.CheckPRs(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := ticketOf(t, e, dep.ID); got.State != tickets.StateDone || got.PRState != tickets.PRMerged {
		t.Fatalf("dependency = %+v", got)
	}
	request, err = e.Assign(t.Context(), "runner-1", []string{"steps"}, nil, false)
	if err != nil || request == nil || request.TicketID != child.ID {
		t.Fatalf("request = %v, err = %v; want the child claimed after its dependency merged", request, err)
	}
}

func TestAChildWaitsWhenItsDependencyProducedNothing(t *testing.T) {
	// A dependency that committed nothing ends failed (see
	// TestNoOpJobCannotEndDone), and a failed dependency keeps its child
	// queued: a person reruns the dependency or cancels the child.
	e := newEngine(t)
	dep := newTicket(t, e, "api")
	child := newDepTicket(t, e, dep.ID)
	if err := e.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	request, err := e.Assign(t.Context(), "runner-1", []string{"steps"}, nil, false)
	if err != nil || request == nil || request.TicketID != dep.ID {
		t.Fatalf("request = %v, err = %v", request, err)
	}
	if err := e.Complete(t.Context(), request.RunID, succeed("no_change", "Nothing to do")); err != nil {
		t.Fatal(err)
	}
	if got := ticketOf(t, e, dep.ID); got.State != tickets.StateFailed || got.PRNumber != 0 {
		t.Fatalf("dependency = %+v", got)
	}
	if err := e.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	request, err = e.Assign(t.Context(), "runner-1", []string{"steps"}, nil, false)
	if err != nil || (request != nil && request.TicketID == child.ID) {
		t.Fatalf("request = %v, err = %v; want the child NOT claimed after a dependency that produced nothing", request, err)
	}
}

// A dependency that ends done with no pull request must unblock its child:
// that is the shape every subtask job has now that pipelines can declare
// pull_request: false.
func TestAChildRunsOnceItsDependencyIsDoneWithNoPullRequest(t *testing.T) {
	e := newEngine(t)
	e.Factory.Presets["subtask"] = factory.Preset{Name: "subtask", NoPullRequest: true, Steps: testPreset().Steps}
	dep, _, err := e.Store.CreateTicket(t.Context(), tickets.NewTicket{Source: "api", Repo: "owner/repo", Title: "Title", Body: "REQ", Agent: "subtask", CreatedBy: "alice", SourceKey: "key:dep-" + t.Name()})
	if err != nil {
		t.Fatal(err)
	}
	child := newDepTicket(t, e, dep.ID)
	if err := e.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	request, err := e.Assign(t.Context(), "runner-1", []string{"steps"}, nil, false)
	if err != nil || request == nil || request.TicketID != dep.ID {
		t.Fatalf("request = %v, err = %v", request, err)
	}
	if err := e.Complete(t.Context(), request.RunID, succeed("no_change", "Merged into the task branch.")); err != nil {
		t.Fatal(err)
	}
	got := ticketOf(t, e, dep.ID)
	if got.State != tickets.StateDone || got.PRNumber != 0 {
		t.Fatalf("dependency = %+v, want done with no PR", got)
	}
	if err := e.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	request, err = e.Assign(t.Context(), "runner-1", []string{"steps"}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if request == nil || request.TicketID != child.ID {
		t.Fatalf("request = %v; want the child claimed once the dependency is done with no PR", request)
	}
}
