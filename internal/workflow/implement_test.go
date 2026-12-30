package workflow_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hgsg11/paracell-factory/internal/domain/port"
	factoryworkflow "github.com/hgsg11/paracell-factory/internal/workflow"
	temporalactivity "go.temporal.io/sdk/activity"
)

func openPullRequest(fakes factoryFakes) {
	fakes.codeReview.lookup = port.PullRequestLookup{Found: true, Repository: testRepository, Number: 77}
}

func TestImplement_AC4_Cellでagentを動かしPRができたらカードをPRレビュー中にする(t *testing.T) {
	fakes := newFakes()
	openPullRequest(fakes)
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.ImplementWorkflowName, ref("71"))

	requireCompleted(t, env)
	want := port.ImplementRequest{Ticket: ref("71"), Model: "opus", Attempt: 1}
	if !slices.Equal(fakes.agent.implements, []port.ImplementRequest{want}) {
		t.Fatalf("implement requests = %+v, want %+v", fakes.agent.implements, want)
	}
	if marks := fakes.tracker.statuses("71"); !slices.Equal(marks, []string{"InReview"}) {
		t.Fatalf("marks = %v, want [InReview]", marks)
	}
}

func TestImplement_AC5_agentがPRを作らなければ最後の発言をエラーとissueのコメントに入れカードを動かさない(t *testing.T) {
	fakes := newFakes()
	fakes.agent.lastMessage = "gh pr create needs approval"
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.ImplementWorkflowName, ref("72"))

	err := requireFailed(t, env)
	if !strings.Contains(err.Error(), "issue o/app#72 (ticket 72): the agent finished without opening a pull request") || !strings.Contains(err.Error(), "gh pr create needs approval") {
		t.Fatalf("workflow error = %v, want the missing pull request and the last message", err)
	}
	if reports := fakes.tracker.reported(); len(reports) != 1 || reports[0].issue != "72" || !strings.Contains(reports[0].message, "gh pr create needs approval") {
		t.Fatalf("failure reports = %+v, want one comment with the last message", reports)
	}
	if marks := fakes.tracker.statuses("72"); len(marks) != 0 {
		t.Fatalf("marks = %v, want none: the card stays implementing", marks)
	}
}

func TestImplement_AC5_agentが失敗し続けたら最後の発言をエラーとissueのコメントに入れカードを動かさない(t *testing.T) {
	fakes := newFakes()
	openPullRequest(fakes)
	fakes.agent.failures = 3
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.ImplementWorkflowName, ref("73"))

	if err := requireFailed(t, env); !strings.Contains(err.Error(), "agent for issue o/app#73 (ticket 73)") || !strings.Contains(err.Error(), "I could not run gh") {
		t.Fatalf("workflow error = %v, want the agent error with the last message", err)
	}
	if reports := fakes.tracker.reported(); len(reports) != 1 || !strings.Contains(reports[0].message, "I could not run gh") {
		t.Fatalf("failure reports = %+v, want one comment with the last message", reports)
	}
	if marks := fakes.tracker.statuses("73"); len(marks) != 0 {
		t.Fatalf("marks = %v, want none", marks)
	}
}

func TestImplement_AC5_コメントに失敗してもagentの失敗をエラーにする(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.reportErr = errors.New("gh: rate limited")
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.ImplementWorkflowName, ref("76"))

	if err := requireFailed(t, env); !strings.Contains(err.Error(), "without opening a pull request") || !strings.Contains(err.Error(), "rate limited") {
		t.Fatalf("workflow error = %v, want both the missing pull request and the report error", err)
	}
}

// pollingSettings polls the issue every few milliseconds: the test
// environment does not skip time while an activity runs.
func pollingSettings() factoryworkflow.Settings {
	settings := testSettings()
	settings.NotPlannedPollInterval = 20 * time.Millisecond
	return settings
}

func TestImplement_AC4_issueがnot_plannedで閉じられたらagentを止めカードを動かさずに終わる(t *testing.T) {
	fakes := newFakes()
	openPullRequest(fakes)
	fakes.agent.onImplement = func(ctx context.Context) error {
		go func() {
			time.Sleep(100 * time.Millisecond)
			fakes.tracker.closeAsNotPlanned("74")
		}()
		<-ctx.Done()
		return ctx.Err()
	}
	env := newEnvironment(t, pollingSettings(), fakes)
	var canceled []string
	env.SetOnActivityCanceledListener(func(info *temporalactivity.Info) {
		canceled = append(canceled, info.ActivityType.Name)
	})

	env.ExecuteWorkflow(factoryworkflow.ImplementWorkflowName, ref("74"))

	requireCompleted(t, env)
	if !slices.Contains(canceled, "Implement") {
		t.Fatalf("canceled activities = %v, want the running Implement agent canceled", canceled)
	}
	if marks := fakes.tracker.statuses("74"); len(marks) != 0 {
		t.Fatalf("marks = %v, want none: not-planned moves the card", marks)
	}
	if fakes.tracker.closedChecks < 2 {
		t.Fatalf("closed checks = %d, want one per poll interval until the issue is closed", fakes.tracker.closedChecks)
	}
}

func TestImplement_AC4_issueが読めなくてもagentを止めずに続ける(t *testing.T) {
	fakes := newFakes()
	openPullRequest(fakes)
	fakes.tracker.closedCheckErr = errors.New("gh: rate limited")
	fakes.agent.onImplement = func(ctx context.Context) error {
		select {
		case <-time.After(200 * time.Millisecond):
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	env := newEnvironment(t, pollingSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.ImplementWorkflowName, ref("75"))

	requireCompleted(t, env)
	if fakes.tracker.closedChecks < 2 {
		t.Fatalf("closed checks = %d, want polls to go on after a failed read", fakes.tracker.closedChecks)
	}
	if marks := fakes.tracker.statuses("75"); !slices.Equal(marks, []string{"InReview"}) {
		t.Fatalf("marks = %v, want [InReview]", marks)
	}
}
