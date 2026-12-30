package workflow_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/hgsg11/paracell-factory/internal/domain/port"
	factoryworkflow "github.com/hgsg11/paracell-factory/internal/workflow"
)

func TestFinish_AC4_PRがマージされたチケットだけを終えてDoneにする(t *testing.T) {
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

func TestFinish_AC4_finishに失敗したらDoneにせず次を続けてworkflowのエラーにする(t *testing.T) {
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
