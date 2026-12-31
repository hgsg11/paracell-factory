package workflow_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/hgsg11/paracell-factory/internal/domain/port"
	factoryworkflow "github.com/hgsg11/paracell-factory/internal/workflow"
)

func TestFinish_AC4_PRがマージされたチケットだけを終えてマージ済みにする(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.inReview = refs("81", "82")
	fakes.codeReview.merged["81"] = port.PullRequestLookup{Found: true, Repository: testRepository, Number: 9}
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.FinishWorkflowName)

	requireCompleted(t, env)
	if want := []string{"81", "82"}; !slices.Equal(fakes.codeReview.asked, want) {
		t.Fatalf("merged pull requests asked for %v, want %v", fakes.codeReview.asked, want)
	}
	if want := []string{"81"}; !slices.Equal(fakes.paracell.finished, want) {
		t.Fatalf("finished = %v, want %v", fakes.paracell.finished, want)
	}
	if want := []mark{{"81", "Done"}}; !slices.Equal(fakes.tracker.allMarks(), want) {
		t.Fatalf("marks = %v, want %v", fakes.tracker.allMarks(), want)
	}
	if len(fakes.paracell.abandoned) != 0 {
		t.Fatalf("abandoned = %v, want none", fakes.paracell.abandoned)
	}
}

func TestFinish_AC4_finishに失敗したらマージ済みにせず次を続けてworkflowのエラーにする(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.inReview = refs("83")
	fakes.codeReview.merged["83"] = port.PullRequestLookup{Found: true, Repository: testRepository, Number: 9}
	fakes.paracell.finishErr = errors.New("exit status 1: cell is dirty")
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.FinishWorkflowName)

	if err := requireFailed(t, env); !strings.Contains(err.Error(), "finish issue o/app#83 (ticket 83)") {
		t.Fatalf("workflow error = %v, want the finish error", err)
	}
	if len(fakes.tracker.allMarks()) != 0 {
		t.Fatalf("marks = %v, want none", fakes.tracker.allMarks())
	}
}

func TestFinish_AC2_マージ済みのカードをPRを読まずカードも動かさずに終える(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.merged = refs("91", "92")
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.FinishWorkflowName)

	requireCompleted(t, env)
	if want := []string{"91", "92"}; !slices.Equal(fakes.paracell.finished, want) {
		t.Fatalf("finished = %v, want %v", fakes.paracell.finished, want)
	}
	if len(fakes.codeReview.asked) != 0 {
		t.Fatalf("merged pull requests asked for %v, want none", fakes.codeReview.asked)
	}
	if len(fakes.tracker.allMarks()) != 0 {
		t.Fatalf("marks = %v, want none", fakes.tracker.allMarks())
	}
}

func TestFinish_AC6_PRレビュー中を終えてマージ済みにしてからマージ済みのカードも終える(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.inReview = refs("93")
	fakes.tracker.merged = refs("94")
	fakes.codeReview.merged["93"] = port.PullRequestLookup{Found: true, Repository: testRepository, Number: 9}
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.FinishWorkflowName)

	requireCompleted(t, env)
	if want := []string{"93", "94"}; !slices.Equal(fakes.paracell.finished, want) {
		t.Fatalf("finished = %v, want %v", fakes.paracell.finished, want)
	}
	if want := []mark{{"93", "Done"}}; !slices.Equal(fakes.tracker.allMarks(), want) {
		t.Fatalf("marks = %v, want %v", fakes.tracker.allMarks(), want)
	}
	if want := []string{"InReviewTickets", "MergedTickets"}; !slices.Equal(fakes.tracker.askedQueries(), want) {
		t.Fatalf("queries = %v, want %v", fakes.tracker.askedQueries(), want)
	}
}

func TestFinish_AC3_片付け済みのマージ済みのカードを次の回にまた読んでもエラーにしない(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.merged = refs("99")
	first := newEnvironment(t, testSettings(), fakes)
	first.ExecuteWorkflow(factoryworkflow.FinishWorkflowName)
	requireCompleted(t, first)
	second := newEnvironment(t, testSettings(), fakes)

	second.ExecuteWorkflow(factoryworkflow.FinishWorkflowName)

	requireCompleted(t, second)
	if want := []string{"99", "99"}; !slices.Equal(fakes.paracell.finished, want) {
		t.Fatalf("finished = %v, want %v", fakes.paracell.finished, want)
	}
	if len(fakes.tracker.allMarks()) != 0 {
		t.Fatalf("marks = %v, want none", fakes.tracker.allMarks())
	}
}

func TestFinish_AC5_マージ済みの1件の片付けに失敗しても残りを続けてworkflowのエラーにする(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.merged = refs("95", "96")
	fakes.paracell.finishErrs["95"] = errors.New("exit status 1: cell is dirty")
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.FinishWorkflowName)

	if err := requireFailed(t, env); !strings.Contains(err.Error(), "finish issue o/app#95 (ticket 95)") {
		t.Fatalf("workflow error = %v, want the finish error of 95", err)
	}
	if !slices.Contains(fakes.paracell.finished, "96") {
		t.Fatalf("finished = %v, want 96 finished after 95 failed", fakes.paracell.finished)
	}
}

func TestFinish_AC5_PRレビュー中の失敗のあともマージ済みのカードを終える(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.inReview = refs("97")
	fakes.tracker.merged = refs("98")
	fakes.codeReview.mergedErr = errors.New("gh: not logged in")
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.FinishWorkflowName)

	if err := requireFailed(t, env); !strings.Contains(err.Error(), "o/app#97") {
		t.Fatalf("workflow error = %v, want the pull request error of 97", err)
	}
	if want := []string{"98"}; !slices.Equal(fakes.paracell.finished, want) {
		t.Fatalf("finished = %v, want %v", fakes.paracell.finished, want)
	}
}

func TestFinish_AC5_マージ済みのカードが読めなければworkflowのエラーにする(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.mergedErr = errors.New("gh: rate limited")
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.FinishWorkflowName)

	if err := requireFailed(t, env); !strings.Contains(err.Error(), "rate limited") {
		t.Fatalf("workflow error = %v, want the board error", err)
	}
}

func TestFinish_AC4_PRが読めなければworkflowのエラーにする(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.inReview = refs("84")
	fakes.codeReview.mergedErr = errors.New("gh: not logged in")
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.FinishWorkflowName)

	if err := requireFailed(t, env); !strings.Contains(err.Error(), "find the merged pull request of issue o/app#84 (ticket 84)") {
		t.Fatalf("workflow error = %v, want the pull request error", err)
	}
	if len(fakes.paracell.finished) != 0 {
		t.Fatalf("finished = %v, want none", fakes.paracell.finished)
	}
}
