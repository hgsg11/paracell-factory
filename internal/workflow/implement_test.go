package workflow_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/hgsg11/paracell-factory/internal/domain/port"
	factoryworkflow "github.com/hgsg11/paracell-factory/internal/workflow"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/workflow"
)

func TestImplement_AC4_Cellでagentを動かしPRを返しボードには触らない(t *testing.T) {
	fakes := newFakes()
	openPullRequest(fakes)
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.ImplementWorkflowName, ref("71"))

	requireCompleted(t, env)
	var lookup port.PullRequestLookup
	if err := env.GetWorkflowResult(&lookup); err != nil {
		t.Fatal(err)
	}
	if !lookup.Found || lookup.Number != 77 {
		t.Fatalf("pull request = %+v, want #77", lookup)
	}
	want := port.ImplementRequest{Workdir: "/project/.paracell/cells/71", Ticket: ref("71"), Model: "opus", Attempt: 1}
	if !slices.Equal(fakes.agent.implements, []port.ImplementRequest{want}) {
		t.Fatalf("implement requests = %+v, want %+v", fakes.agent.implements, want)
	}
	if marks := fakes.tracker.statuses("71"); len(marks) != 0 {
		t.Fatalf("marks = %v, want none: the caller moves the card", marks)
	}
}

func TestImplement_AC4_agentがPRを作らなければエラーにする(t *testing.T) {
	fakes := newFakes()
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.ImplementWorkflowName, ref("72"))

	if !env.IsWorkflowCompleted() {
		t.Fatal("workflow did not complete")
	}
	if err := env.GetWorkflowError(); err == nil || !strings.Contains(err.Error(), "issue o/app#72 (ticket 72): the agent finished without opening a pull request") {
		t.Fatalf("workflow error = %v, want the missing pull request", err)
	}
}

func TestTicket_AC4_開始したらimplement_IDのimplementワークフローを子として呼ぶ(t *testing.T) {
	fakes := newFakes()
	openPullRequest(fakes)
	fakes.codeReview.states = []port.PullRequestState{port.PullRequestMerged}
	env := newEnvironment(t, testSettings(), fakes)
	signalStarted(env, "73")
	var children []string
	env.SetOnChildWorkflowStartedListener(func(info *workflow.Info, _ workflow.Context, _ converter.EncodedValues) {
		children = append(children, info.WorkflowType.Name+" "+info.WorkflowExecution.ID)
	})

	env.ExecuteWorkflow(factoryworkflow.TicketWorkflowName, enqueuedEvent("73"))

	requireCompleted(t, env)
	if want := []string{"implement implement-73"}; !slices.Equal(children, want) {
		t.Fatalf("child workflows = %v, want %v", children, want)
	}
	if want := []string{"Queued", "Implementing", "InReview", "Done"}; !slices.Equal(fakes.tracker.statuses("73"), want) {
		t.Fatalf("marks = %v, want %v", fakes.tracker.statuses("73"), want)
	}
}
