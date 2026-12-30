package workflow_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/hgsg11/paracell-factory/internal/domain/port"
	factoryworkflow "github.com/hgsg11/paracell-factory/internal/workflow"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
)

type startedImplement struct {
	workflowID string
	ticket     port.TicketRef
}

func recordImplementStarts(t *testing.T, env *testsuite.TestWorkflowEnvironment) *[]startedImplement {
	t.Helper()
	var started []startedImplement
	env.SetOnChildWorkflowStartedListener(func(info *workflow.Info, _ workflow.Context, args converter.EncodedValues) {
		var ticket port.TicketRef
		if err := args.Get(&ticket); err != nil {
			t.Errorf("read the input of %s: %v", info.WorkflowExecution.ID, err)
		}
		started = append(started, startedImplement{workflowID: info.WorkflowType.Name + " " + info.WorkflowExecution.ID, ticket: ticket})
	})
	return &started
}

func implementIDs(started []startedImplement) []string {
	var ids []string
	for _, s := range started {
		ids = append(ids, s.workflowID)
	}
	return ids
}

func TestDispatch_AC4_キュー済みのチケットを開始し実装中にしてimplementを起動する(t *testing.T) {
	fakes := newFakes()
	openPullRequest(fakes)
	fakes.tracker.queued = refs("1", "2")
	env := newEnvironment(t, testSettings(), fakes)
	started := recordImplementStarts(t, env)

	env.ExecuteWorkflow(factoryworkflow.DispatchWorkflowName)

	requireCompleted(t, env)
	if want := []string{"1", "2"}; !slices.Equal(fakes.paracell.started, want) {
		t.Fatalf("started = %v, want %v", fakes.paracell.started, want)
	}
	for _, id := range []string{"1", "2"} {
		if got := fakes.tracker.statuses(id); len(got) == 0 || got[0] != "Implementing" {
			t.Fatalf("marks of %s = %v, want Implementing first", id, got)
		}
	}
	want := []startedImplement{
		{workflowID: "implement implement-1", ticket: ref("1")},
		{workflowID: "implement implement-2", ticket: ref("2")},
	}
	if !slices.Equal(*started, want) {
		t.Fatalf("implement workflows = %+v, want %+v", *started, want)
	}
}

func TestDispatch_AC4_空き枠は上限から実装中の枚数を引いて数えキュー済みの順に開始する(t *testing.T) {
	fakes := newFakes()
	openPullRequest(fakes)
	fakes.tracker.implementing = refs("1", "2")
	fakes.tracker.queued = refs("5", "3", "4")
	env := newEnvironment(t, testSettings(), fakes)
	started := recordImplementStarts(t, env)

	env.ExecuteWorkflow(factoryworkflow.DispatchWorkflowName)

	requireCompleted(t, env)
	if want := []string{"5"}; !slices.Equal(fakes.paracell.started, want) {
		t.Fatalf("started = %v, want %v", fakes.paracell.started, want)
	}
	if want := []string{"implement implement-5"}; !slices.Equal(implementIDs(*started), want) {
		t.Fatalf("implement workflows = %v, want %v", implementIDs(*started), want)
	}
}

func TestDispatch_AC2_空き枠がなければキュー済みを見送りとして読むだけで開始しない(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.implementing = refs("1", "2")
	fakes.tracker.queued = refs("3")
	settings := testSettings()
	settings.MaxImplementing = 1
	env := newEnvironment(t, settings, fakes)

	env.ExecuteWorkflow(factoryworkflow.DispatchWorkflowName)

	requireCompleted(t, env)
	if len(fakes.paracell.started) != 0 {
		t.Fatalf("start calls = %v, want none", fakes.paracell.started)
	}
	if want := []string{"ImplementingTickets", "QueuedTickets"}; !slices.Equal(fakes.tracker.askedQueries(), want) {
		t.Fatalf("queries = %v, want %v", fakes.tracker.askedQueries(), want)
	}
}

func TestDispatch_AC6_開始に失敗したチケットは飛ばして次を開始し枠を使わずリトライもしない(t *testing.T) {
	fakes := newFakes()
	openPullRequest(fakes)
	fakes.tracker.queued = refs("1", "2")
	fakes.paracell.startErrs["1"] = errors.New("exit status 1: ticket 1 waits for ticket 40")
	settings := testSettings()
	settings.MaxImplementing = 1
	env := newEnvironment(t, settings, fakes)
	started := recordImplementStarts(t, env)

	env.ExecuteWorkflow(factoryworkflow.DispatchWorkflowName)

	requireCompleted(t, env)
	if want := []string{"1", "2"}; !slices.Equal(fakes.paracell.started, want) {
		t.Fatalf("start calls = %v, want %v with one attempt for issue o/app#1 (ticket 1)", fakes.paracell.started, want)
	}
	if len(fakes.tracker.statuses("1")) != 0 {
		t.Fatalf("marks of 1 = %v, want none: the card stays queued", fakes.tracker.statuses("1"))
	}
	if want := []string{"implement implement-2"}; !slices.Equal(implementIDs(*started), want) {
		t.Fatalf("implement workflows = %v, want %v", implementIDs(*started), want)
	}
	if len(fakes.tracker.reported()) != 0 {
		t.Fatalf("failures = %+v, want none for a failed start", fakes.tracker.reported())
	}
}

func TestDispatch_AC4_実装中にできなければimplementを起動せず次を続けてworkflowのエラーにする(t *testing.T) {
	fakes := newFakes()
	openPullRequest(fakes)
	fakes.tracker.queued = refs("1", "2")
	fakes.tracker.markErrs[mark{issue: "1", status: "Implementing"}] = errors.New("gh: forbidden")
	env := newEnvironment(t, testSettings(), fakes)
	started := recordImplementStarts(t, env)

	env.ExecuteWorkflow(factoryworkflow.DispatchWorkflowName)

	if err := requireFailed(t, env); !strings.Contains(err.Error(), "mark issue o/app#1 (ticket 1) as implementing on the board") {
		t.Fatalf("workflow error = %v, want the failed mark of ticket 1", err)
	}
	if want := []string{"implement implement-2"}; !slices.Equal(implementIDs(*started), want) {
		t.Fatalf("implement workflows = %v, want %v", implementIDs(*started), want)
	}
}
