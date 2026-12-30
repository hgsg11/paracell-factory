package workflow_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	factoryworkflow "github.com/hgsg11/paracell-factory/internal/workflow"
)

func TestNotPlanned_AC4_開始前のチケットはdropして実装対象外にする(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.notPlannedUnstarted = refs("22", "23")
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.NotPlannedWorkflowName)

	requireCompleted(t, env)
	if want := []string{"22", "23"}; !slices.Equal(fakes.paracell.dropped, want) {
		t.Fatalf("dropped = %v, want %v", fakes.paracell.dropped, want)
	}
	if want := []mark{{"22", "NotPlanned"}, {"23", "NotPlanned"}}; !slices.Equal(fakes.tracker.allMarks(), want) {
		t.Fatalf("marks = %v, want %v", fakes.tracker.allMarks(), want)
	}
	if len(fakes.paracell.abandoned) != 0 {
		t.Fatalf("abandoned = %v, want none", fakes.paracell.abandoned)
	}
}

func TestNotPlanned_AC4_開始後のチケットはabandonして実装対象外にする(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.notPlannedStarted = refs("25")
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.NotPlannedWorkflowName)

	requireCompleted(t, env)
	if want := []string{"25"}; !slices.Equal(fakes.paracell.abandoned, want) {
		t.Fatalf("abandoned = %v, want %v", fakes.paracell.abandoned, want)
	}
	if want := []mark{{"25", "NotPlanned"}}; !slices.Equal(fakes.tracker.allMarks(), want) {
		t.Fatalf("marks = %v, want %v", fakes.tracker.allMarks(), want)
	}
	if len(fakes.paracell.dropped) != 0 {
		t.Fatalf("dropped = %v, want none", fakes.paracell.dropped)
	}
}

func TestNotPlanned_AC7_abandonに失敗したらリトライせずその内容でReportFailureを呼び実装対象外にしない(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.notPlannedStarted = refs("26", "27")
	fakes.paracell.abandonErrs = []error{errors.New("ticket 26 is a dependency of ticket 40")}
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.NotPlannedWorkflowName)

	requireCompleted(t, env)
	if want := []string{"26", "27"}; !slices.Equal(fakes.paracell.abandoned, want) {
		t.Fatalf("abandoned = %v, want %v with one attempt each", fakes.paracell.abandoned, want)
	}
	reports := fakes.tracker.reported()
	if len(reports) != 1 || reports[0].issue != "26" || !strings.Contains(reports[0].message, "ticket 26 is a dependency of ticket 40") {
		t.Fatalf("failures = %+v, want one report for 26 with the abandon error", reports)
	}
	if want := []mark{{"27", "NotPlanned"}}; !slices.Equal(fakes.tracker.allMarks(), want) {
		t.Fatalf("marks = %v, want %v", fakes.tracker.allMarks(), want)
	}
}

func TestNotPlanned_AC4_dropに失敗したら実装対象外にせず次を続けてworkflowのエラーにする(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.notPlannedUnstarted = refs("31", "32")
	fakes.paracell.dropErrs["31"] = errors.New("exit status 1")
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.NotPlannedWorkflowName)

	if err := requireFailed(t, env); !strings.Contains(err.Error(), "dequeue issue o/app#31 (ticket 31)") {
		t.Fatalf("workflow error = %v, want the drop error of ticket 31", err)
	}
	if want := []mark{{"32", "NotPlanned"}}; !slices.Equal(fakes.tracker.allMarks(), want) {
		t.Fatalf("marks = %v, want %v", fakes.tracker.allMarks(), want)
	}
}

func TestNotPlanned_AC4_失敗報告に失敗したらworkflowのエラーにする(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.notPlannedStarted = refs("33")
	fakes.paracell.abandonErrs = []error{errors.New("abandon failed")}
	fakes.tracker.reportErr = errors.New("gh: not logged in")
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.NotPlannedWorkflowName)

	if err := requireFailed(t, env); !strings.Contains(err.Error(), "report the failure of issue o/app#33 (ticket 33)") {
		t.Fatalf("workflow error = %v, want the report error", err)
	}
}
