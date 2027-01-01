package workflow_test

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	factory "github.com/hgsg11/paracell-factory/internal"
	factoryworkflow "github.com/hgsg11/paracell-factory/internal/workflow"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/worker"
)

const testWorkflowID = "default-test-workflow-id"

func newInterceptedEnvironment(t *testing.T, settings factoryworkflow.Settings, fakes factoryFakes, logger *recordingLogger) *testsuite.TestWorkflowEnvironment {
	t.Helper()
	env := newLoggedEnvironment(t, settings, fakes, logger)
	env.SetWorkerOptions(worker.Options{Interceptors: factory.Interceptors()})
	return env
}

func requireWorkflowRun(t *testing.T, logger *recordingLogger, workflowID string, result string) {
	t.Helper()
	started, finished := false, false
	for _, logged := range logger.named(factory.WorkflowStartedEvent) {
		started = started || logged.keyvals["workflow"] == workflowID
	}
	for _, logged := range logger.named(factory.WorkflowFinishedEvent) {
		finished = finished || logged.keyvals["workflow"] == workflowID && logged.keyvals["result"] == result
	}
	if !started || !finished {
		t.Fatalf("workflow %s: started = %v, finished with %q = %v in %+v", workflowID, started, result, finished, logger.events)
	}
}

// activityLines returns the activity lines of the workflow, by activity name.
func activityLines(logger *recordingLogger, workflowID string) map[string][]loggedEvent {
	lines := map[string][]loggedEvent{}
	for _, logged := range logger.named(factory.ActivityEvent) {
		if logged.keyvals["workflow"] == workflowID {
			name, _ := logged.keyvals["activity"].(string)
			lines[name] = append(lines[name], logged)
		}
	}
	return lines
}

func requireActivityNames(t *testing.T, logger *recordingLogger, workflowID string, names ...string) map[string][]loggedEvent {
	t.Helper()
	lines := activityLines(logger, workflowID)
	if len(lines) != len(names) {
		t.Fatalf("activity lines of %s = %+v, want %v", workflowID, lines, names)
	}
	for _, name := range names {
		if len(lines[name]) == 0 {
			t.Fatalf("no activity line of %s in %s: %+v", name, workflowID, lines)
		}
	}
	return lines
}

func requireTicketLine(t *testing.T, line loggedEvent, ticketID string) {
	t.Helper()
	if line.keyvals["ticket"] != ticketID || line.keyvals["issue"] != "o/app#"+ticketID {
		t.Fatalf("line %+v, want ticket %s and issue o/app#%s", line, ticketID, ticketID)
	}
}

func TestEvents_AC2_何もしなかった回もworkflowの開始と終了とすべてのactivityを残す(t *testing.T) {
	for _, tc := range []struct {
		workflow   string
		activities []string
	}{
		{factoryworkflow.EnqueueWorkflowName, []string{"ReadyTickets"}},
		{factoryworkflow.DispatchWorkflowName, []string{"ImplementingTickets", "QueuedTickets"}},
		{factoryworkflow.FinishWorkflowName, []string{"InReviewTickets", "MergedTickets"}},
		{factoryworkflow.WithdrawWorkflowName, []string{"WithdrawnTickets"}},
		{factoryworkflow.NotPlannedWorkflowName, []string{"NotPlannedUnstartedTickets", "NotPlannedStartedTickets"}},
	} {
		t.Run(tc.workflow, func(t *testing.T) {
			logger := &recordingLogger{}
			env := newInterceptedEnvironment(t, testSettings(), newFakes(), logger)

			env.ExecuteWorkflow(tc.workflow)

			requireCompleted(t, env)
			requireWorkflowRun(t, logger, testWorkflowID, "completed")
			lines := requireActivityNames(t, logger, testWorkflowID, tc.activities...)
			for _, name := range tc.activities {
				line := lines[name][0]
				if line.keyvals["result"] != "completed" || line.keyvals["attempt"] != int32(1) || line.keyvals["ticket"] != nil {
					t.Errorf("line of %s = %+v, want completed on the first attempt without a ticket", name, line)
				}
			}
		})
	}
}

func TestEvents_AC3_チケットを引数にとるactivityの行にticketとissueを付ける(t *testing.T) {
	fakes := newFakes()
	openPullRequest(fakes)
	fakes.tracker.queued = refs("6")
	logger := &recordingLogger{}
	env := newInterceptedEnvironment(t, testSettings(), fakes, logger)

	env.ExecuteWorkflow(factoryworkflow.DispatchWorkflowName)

	requireCompleted(t, env)
	lines := requireActivityNames(t, logger, testWorkflowID, "ImplementingTickets", "QueuedTickets", "StartTicket", "MarkImplementing")
	requireTicketLine(t, lines["StartTicket"][0], "6")
	requireTicketLine(t, lines["MarkImplementing"][0], "6")
	implementID := factoryworkflow.ImplementWorkflowID("6")
	requireWorkflowRun(t, logger, implementID, "completed")
	implementLines := requireActivityNames(t, logger, implementID, "Implement", "FindPullRequest", "MarkInReview")
	for _, name := range []string{"Implement", "FindPullRequest", "MarkInReview"} {
		requireTicketLine(t, implementLines[name][0], "6")
	}
	if output := implementLines["FindPullRequest"][0].keyvals["output"]; output == nil {
		t.Fatalf("FindPullRequest line = %+v, want its result", implementLines["FindPullRequest"][0])
	}
}

func TestEvents_AC2_implementの開始と終了にチケットを付け失敗した試行もエラー文と残す(t *testing.T) {
	fakes := newFakes()
	logger := &recordingLogger{}
	env := newInterceptedEnvironment(t, testSettings(), fakes, logger)

	env.ExecuteWorkflow(factoryworkflow.ImplementWorkflowName, ref("10"))

	requireFailed(t, env)
	requireWorkflowRun(t, logger, testWorkflowID, "failed")
	for _, event := range []string{factory.WorkflowStartedEvent, factory.WorkflowFinishedEvent} {
		requireTicketLine(t, logger.named(event)[0], "10")
	}
	finished := logger.named(factory.WorkflowFinishedEvent)[0]
	if err, ok := finished.keyvals["error"].(error); !ok || !strings.Contains(err.Error(), "without opening a pull request") {
		t.Fatalf("finished line = %+v, want the error", finished)
	}
	requireActivityNames(t, logger, testWorkflowID, "Implement", "FindPullRequest", "ReportFailure")
}

func TestEvents_AC2_activityは試行のたびに1行書きエラーの試行はエラー文を付ける(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.ready = refs("5")
	fakes.agent.accepts["5"] = true
	fakes.tracker.markErrs[mark{issue: "5", status: "Queued"}] = errors.New("board unavailable")
	logger := &recordingLogger{}
	env := newInterceptedEnvironment(t, testSettings(), fakes, logger)

	env.ExecuteWorkflow(factoryworkflow.EnqueueWorkflowName)

	requireFailed(t, env)
	requireWorkflowRun(t, logger, testWorkflowID, "failed")
	marks := activityLines(logger, testWorkflowID)["MarkQueued"]
	if len(marks) < 2 {
		t.Fatalf("MarkQueued lines = %+v, want one per attempt", marks)
	}
	for i, line := range marks {
		err, ok := line.keyvals["error"].(error)
		if line.keyvals["result"] != "failed" || !ok || !strings.Contains(err.Error(), "board unavailable") || line.keyvals["attempt"] != int32(i+1) {
			t.Errorf("attempt %d = %+v, want failed with the error", i+1, line)
		}
		requireTicketLine(t, line, "5")
	}
	queue := activityLines(logger, testWorkflowID)["QueueTicket"]
	if len(queue) != 1 {
		t.Fatalf("QueueTicket lines = %+v, want one", queue)
	}
	requireTicketLine(t, queue[0], "5")
}

func TestEvents_AC1_workflowのコードにログ呼び出しが残っていない(t *testing.T) {
	paths, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		checked++
		ast.Inspect(file, func(node ast.Node) bool {
			if selector, ok := node.(*ast.SelectorExpr); ok && selector.Sel.Name == "GetLogger" {
				t.Errorf("%s calls GetLogger; the interceptor writes the log", path)
			}
			return true
		})
	}
	if checked == 0 {
		t.Fatal("no workflow file was parsed")
	}
	if _, err := os.Stat("events.go"); !os.IsNotExist(err) {
		t.Fatalf("events.go exists (stat error: %v), want the logging helpers removed", err)
	}
}
