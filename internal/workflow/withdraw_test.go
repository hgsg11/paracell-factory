package workflow_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	factoryworkflow "github.com/hgsg11/paracell-factory/internal/workflow"
)

func TestWithdraw_AC4_キューから外されたチケットをdropしカードは動かさない(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.withdrawn = refs("28", "29")
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.WithdrawWorkflowName)

	requireCompleted(t, env)
	if want := []string{"28", "29"}; !slices.Equal(fakes.paracell.dropped, want) {
		t.Fatalf("dropped = %v, want %v", fakes.paracell.dropped, want)
	}
	if len(fakes.tracker.allMarks()) != 0 {
		t.Fatalf("marks = %v, want none", fakes.tracker.allMarks())
	}
}

func TestWithdraw_AC4_dropに失敗しても次を続けてworkflowのエラーにする(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.withdrawn = refs("28", "29")
	fakes.paracell.dropErrs["28"] = errors.New("exit status 1: ticket 28 is started")
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.WithdrawWorkflowName)

	if err := requireFailed(t, env); !strings.Contains(err.Error(), "dequeue issue o/app#28 (ticket 28)") {
		t.Fatalf("workflow error = %v, want the drop error of ticket 28", err)
	}
	if !slices.Contains(fakes.paracell.dropped, "29") {
		t.Fatalf("dropped = %v, want 29 dropped too", fakes.paracell.dropped)
	}
}
