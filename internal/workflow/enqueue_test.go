package workflow_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/hgsg11/paracell-factory/internal/domain/port"
	factoryworkflow "github.com/hgsg11/paracell-factory/internal/workflow"
)

func TestEnqueue_AC4_ReadyTicketsのissueを登録してカードをキュー済みにする(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.ready = refs("10")
	fakes.agent.accepts["10"] = true
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.EnqueueWorkflowName)

	requireCompleted(t, env)
	if want := []string{"10"}; !slices.Equal(fakes.agent.queued, want) {
		t.Fatalf("queued = %v, want %v", fakes.agent.queued, want)
	}
	if want := []string{"Queued"}; !slices.Equal(fakes.tracker.statuses("10"), want) {
		t.Fatalf("marks = %v, want %v", fakes.tracker.statuses("10"), want)
	}
	if len(fakes.tracker.reported()) != 0 {
		t.Fatalf("failures = %+v, want none", fakes.tracker.reported())
	}
}

func TestEnqueue_AC4_中身が原因の拒否はReportFailureを呼びカードを動かさない(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.ready = refs("11")
	fakes.agent.queueReport = port.QueueReport{Result: port.QueueResultRejected, Message: "no file matches the ticket"}
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.EnqueueWorkflowName)

	requireCompleted(t, env)
	if want := []failureReport{{issue: "11", message: "no file matches the ticket"}}; !slices.Equal(fakes.tracker.reported(), want) {
		t.Fatalf("failures = %+v, want %+v", fakes.tracker.reported(), want)
	}
	if len(fakes.tracker.statuses("11")) != 0 {
		t.Fatalf("marks = %v; want none", fakes.tracker.statuses("11"))
	}
}

func TestEnqueue_AC4_前提のチケット待ちの後回しは何もしない(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.ready = refs("12")
	fakes.agent.queueReport = port.QueueReport{Result: port.QueueResultDeferred, Message: "ticket 40 is not queued yet"}
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.EnqueueWorkflowName)

	requireCompleted(t, env)
	if len(fakes.tracker.reported()) != 0 || len(fakes.tracker.statuses("12")) != 0 {
		t.Fatalf("failures = %+v, marks = %v; want nothing", fakes.tracker.reported(), fakes.tracker.statuses("12"))
	}
}

func TestEnqueue_AC8_知らない取り込み結果はカードも失敗報告も動かさずworkflowのエラーにする(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.ready = refs("16")
	fakes.agent.queueReport = port.QueueReport{Result: port.QueueResult("")}
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.EnqueueWorkflowName)

	if err := requireFailed(t, env); !strings.Contains(err.Error(), `queue issue o/app#16 (ticket 16): unknown queue result ""`) {
		t.Fatalf("workflow error = %v, want the unknown queue result of issue o/app#16 (ticket 16)", err)
	}
	if len(fakes.tracker.allMarks()) != 0 || len(fakes.tracker.reported()) != 0 {
		t.Fatalf("marks = %v, failures = %+v; want none", fakes.tracker.allMarks(), fakes.tracker.reported())
	}
}

func TestEnqueue_AC4_一時的なエラーは要対応にせず次のissueを続けてworkflowのエラーにする(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.ready = refs("13", "14")
	fakes.agent.queueErr = errors.New("claude exited with status 1")
	fakes.agent.accepts["14"] = true
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.EnqueueWorkflowName)

	if err := requireFailed(t, env); !strings.Contains(err.Error(), "queue issue o/app#13 (ticket 13)") || !strings.Contains(err.Error(), "claude exited with status 1") {
		t.Fatalf("workflow error = %v, want the queue error of issue o/app#13 (ticket 13)", err)
	}
	if len(fakes.tracker.reported()) != 0 {
		t.Fatalf("failures = %+v, want none for a transient error", fakes.tracker.reported())
	}
	if want := []string{"Queued"}; !slices.Equal(fakes.tracker.statuses("14"), want) {
		t.Fatalf("marks of 14 = %v, want %v", fakes.tracker.statuses("14"), want)
	}
}

func TestEnqueue_AC4_MarkQueuedに失敗しても次のissueを続けてworkflowのエラーにする(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.ready = refs("31", "32")
	fakes.agent.accepts["31"] = true
	fakes.agent.accepts["32"] = true
	fakes.tracker.markErrs[mark{issue: "31", status: "Queued"}] = errors.New("gh: missing the project scope")
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.EnqueueWorkflowName)

	if err := requireFailed(t, env); !strings.Contains(err.Error(), "mark issue o/app#31 (ticket 31) as queued on the board") {
		t.Fatalf("workflow error = %v, want the failed mark of issue o/app#31 (ticket 31)", err)
	}
	if want := []string{"Queued"}; !slices.Equal(fakes.tracker.statuses("32"), want) {
		t.Fatalf("marks of 32 = %v, want %v", fakes.tracker.statuses("32"), want)
	}
}

func TestEnqueue_AC4_ReadyTicketsの順にエージェントへ渡す(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.ready = refs("20", "21")
	fakes.agent.accepts["20"] = true
	fakes.agent.accepts["21"] = true
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.EnqueueWorkflowName)

	requireCompleted(t, env)
	if want := []string{"20", "21"}; !slices.Equal(fakes.agent.queued, want) {
		t.Fatalf("queued = %v, want %v", fakes.agent.queued, want)
	}
}

func TestEnqueue_AC4_2つのリポジトリの同じ番号のissueは別のチケットとして登録する(t *testing.T) {
	fakes := newFakes()
	app := port.TicketRef{ID: "3001", Repository: "o/app", Number: 7}
	web := port.TicketRef{ID: "4001", Repository: "o/web", Number: 7}
	fakes.tracker.ready = []port.TicketRef{app, web}
	fakes.agent.accepts["3001"] = true
	fakes.agent.accepts["4001"] = true
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.EnqueueWorkflowName)

	requireCompleted(t, env)
	if want := []string{"3001", "4001"}; !slices.Equal(fakes.agent.queued, want) {
		t.Fatalf("queued = %v, want %v", fakes.agent.queued, want)
	}
	if want := []mark{{"3001", "Queued"}, {"4001", "Queued"}}; !slices.Equal(fakes.tracker.allMarks(), want) {
		t.Fatalf("marks = %v, want %v", fakes.tracker.allMarks(), want)
	}
}

func TestEnqueue_AC4_キュー登録にキュー済み実装中PRレビュー中のチケットの参照を渡す(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.queued = refs("15")
	fakes.tracker.implementing = refs("16")
	fakes.tracker.inReview = refs("18")
	fakes.tracker.ready = refs("17")
	fakes.agent.accepts["17"] = true
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.EnqueueWorkflowName)

	requireCompleted(t, env)
	if len(fakes.agent.queueRuns) != 1 || !slices.Equal(fakes.agent.queueRuns[0], refs("15", "16", "18")) {
		t.Fatalf("running tickets given to the queue agent = %+v, want %+v", fakes.agent.queueRuns, refs("15", "16", "18"))
	}
}

func TestEnqueue_AC4_実装待ちがなければボードをほかに読まない(t *testing.T) {
	fakes := newFakes()
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.EnqueueWorkflowName)

	requireCompleted(t, env)
	if want := []string{"ReadyTickets"}; !slices.Equal(fakes.tracker.askedQueries(), want) {
		t.Fatalf("queries = %v, want %v", fakes.tracker.askedQueries(), want)
	}
}
