package workflow_test

import (
	"errors"
	"testing"

	factoryworkflow "github.com/hgsg11/paracell-factory/internal/workflow"
)

const testWorkflowID = "default-test-workflow-id"

func requireTicketEvent(t *testing.T, logger *recordingLogger, event string, ticketID string, result string) {
	t.Helper()
	for _, logged := range logger.named(event) {
		if logged.keyvals["ticket"] == ticketID && logged.keyvals["result"] == result && logged.keyvals["issue"] == "o/app#"+ticketID && logged.keyvals["workflow"] == testWorkflowID {
			return
		}
	}
	t.Fatalf("no %q event of ticket %s with result %q, the issue, and the workflow ID in %+v", event, ticketID, result, logger.events)
}

func requireRunEvent(t *testing.T, logger *recordingLogger, event string, result string) {
	t.Helper()
	for _, logged := range logger.named(event) {
		if logged.keyvals["result"] == result && logged.keyvals["workflow"] == testWorkflowID {
			return
		}
	}
	t.Fatalf("no %q run event with result %q and the workflow ID in %+v", event, result, logger.events)
}

func TestEvents_AC1_対象0件のenqueueとdispatchの回も結果とworkflow_IDを付けて残す(t *testing.T) {
	for _, tc := range []struct{ workflow, event, result string }{
		{factoryworkflow.EnqueueWorkflowName, "enqueue", "no ready tickets"},
		{factoryworkflow.DispatchWorkflowName, "dispatch", "no queued tickets"},
	} {
		t.Run(tc.workflow, func(t *testing.T) {
			logger := &recordingLogger{}
			env := newLoggedEnvironment(t, testSettings(), newFakes(), logger)

			env.ExecuteWorkflow(tc.workflow)

			requireCompleted(t, env)
			requireRunEvent(t, logger, tc.event, tc.result)
		})
	}
}

func TestEvents_AC2_キュー登録と着手と見送りをチケットごとに残す(t *testing.T) {
	fakes := newFakes()
	fakes.agent.accepts["5"] = true
	fakes.tracker.ready = refs("5")
	logger := &recordingLogger{}
	env := newLoggedEnvironment(t, testSettings(), fakes, logger)

	env.ExecuteWorkflow(factoryworkflow.EnqueueWorkflowName)

	requireCompleted(t, env)
	requireTicketEvent(t, logger, "queue result", "5", "queued")
	requireTicketEvent(t, logger, "ticket queued", "5", "marked")

	fakes = newFakes()
	openPullRequest(fakes)
	fakes.tracker.queued = refs("6", "7")
	settings := testSettings()
	settings.MaxImplementing = 1
	logger = &recordingLogger{}
	env = newLoggedEnvironment(t, settings, fakes, logger)

	env.ExecuteWorkflow(factoryworkflow.DispatchWorkflowName)

	requireCompleted(t, env)
	requireTicketEvent(t, logger, "ticket started", "6", "started")
	requireTicketEvent(t, logger, "start skipped", "7", "no free slot")
}

func TestEvents_AC2_開始できなかったチケットを見送りとして残す(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.queued = refs("8")
	fakes.paracell.startErrs["8"] = errors.New("exit status 1: ticket 8 waits for ticket 40")
	logger := &recordingLogger{}
	env := newLoggedEnvironment(t, testSettings(), fakes, logger)

	env.ExecuteWorkflow(factoryworkflow.DispatchWorkflowName)

	requireCompleted(t, env)
	requireTicketEvent(t, logger, "start skipped", "8", "not started")
}

func TestEvents_AC2_agentの起動と終了とPRの検出と失敗を残す(t *testing.T) {
	fakes := newFakes()
	openPullRequest(fakes)
	logger := &recordingLogger{}
	env := newLoggedEnvironment(t, testSettings(), fakes, logger)

	env.ExecuteWorkflow(factoryworkflow.ImplementWorkflowName, ref("9"))

	requireCompleted(t, env)
	requireTicketEvent(t, logger, "implementation agent started", "9", "started")
	requireTicketEvent(t, logger, "implementation agent finished", "9", "finished")
	requireTicketEvent(t, logger, "pull request found", "9", "found")

	fakes = newFakes()
	logger = &recordingLogger{}
	env = newLoggedEnvironment(t, testSettings(), fakes, logger)

	env.ExecuteWorkflow(factoryworkflow.ImplementWorkflowName, ref("10"))

	requireFailed(t, env)
	requireTicketEvent(t, logger, "pull request found", "10", "not found")
	requireTicketEvent(t, logger, "implement failed", "10", "no pull request")
}
