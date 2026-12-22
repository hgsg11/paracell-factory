package workflow_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/hgsg11/paracell-factory/internal/domain/port"
	factoryworkflow "github.com/hgsg11/paracell-factory/internal/workflow"
)

func TestEnqueue_AC4_ReadyTicketsのissueを登録してticket_enqueuedをticketへだけ発行する(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.ready = refs("10")
	fakes.agent.accepts["10"] = true
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.EnqueueWorkflowName)

	requireCompleted(t, env)
	if want := []string{"10"}; !slices.Equal(fakes.agent.queued, want) {
		t.Fatalf("queued = %v, want %v", fakes.agent.queued, want)
	}
	if want := []string{"ticket-10 ticket.enqueued"}; !slices.Equal(fakes.events.targets(), want) {
		t.Fatalf("deliveries = %v, want %v", fakes.events.targets(), want)
	}
	if want := []string{factoryworkflow.TicketWorkflowName}; !slices.Equal(fakes.events.workflowTypes(), want) {
		t.Fatalf("workflow types = %v, want signal-with-start of %v", fakes.events.workflowTypes(), want)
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
	if len(fakes.events.targets()) != 0 || len(fakes.tracker.statuses("11")) != 0 {
		t.Fatalf("deliveries = %v, marks = %v; want none", fakes.events.targets(), fakes.tracker.statuses("11"))
	}
}

func TestEnqueue_AC4_前提のチケット待ちの後回しは何もしない(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.ready = refs("12")
	fakes.agent.queueReport = port.QueueReport{Result: port.QueueResultDeferred, Message: "ticket 40 is not queued yet"}
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.EnqueueWorkflowName)

	requireCompleted(t, env)
	if len(fakes.tracker.reported()) != 0 || len(fakes.events.targets()) != 0 || len(fakes.tracker.statuses("12")) != 0 {
		t.Fatalf("failures = %+v, deliveries = %v, marks = %v; want nothing", fakes.tracker.reported(), fakes.events.targets(), fakes.tracker.statuses("12"))
	}
}

func TestEnqueue_AC8_知らない取り込み結果はイベントも失敗報告も出さずworkflowのエラーにする(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.ready = refs("16")
	fakes.agent.queueReport = port.QueueReport{Result: port.QueueResult("")}
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.EnqueueWorkflowName)

	if !env.IsWorkflowCompleted() {
		t.Fatal("workflow did not complete")
	}
	if err := env.GetWorkflowError(); err == nil || !strings.Contains(err.Error(), `queue issue o/app#16 (ticket 16): unknown queue result ""`) {
		t.Fatalf("workflow error = %v, want the unknown queue result of issue o/app#16 (ticket 16)", err)
	}
	if len(fakes.events.targets()) != 0 || len(fakes.tracker.reported()) != 0 {
		t.Fatalf("deliveries = %v, failures = %+v; want none", fakes.events.targets(), fakes.tracker.reported())
	}
}

func TestEnqueue_AC8_エージェントがqueuedと報告したらパラセルに確かめずにticket_enqueuedを発行する(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.ready = refs("15")
	fakes.agent.queueReport = port.QueueReport{Result: port.QueueResultQueued, Message: "queued 15"}
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.EnqueueWorkflowName)

	requireCompleted(t, env)
	if want := []string{"ticket-15 ticket.enqueued"}; !slices.Equal(fakes.events.targets(), want) {
		t.Fatalf("deliveries = %v, want %v", fakes.events.targets(), want)
	}
	if fakes.running.listCalls() != 1 {
		t.Fatalf("RunningTickets calls = %d, want only the one before the board queries", fakes.running.listCalls())
	}
	if len(fakes.tracker.reported()) != 0 {
		t.Fatalf("failures = %+v, want none", fakes.tracker.reported())
	}
}

func TestEnqueue_AC4_一時的なエラーは要対応にせず次のissueを続けてworkflowのエラーにする(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.ready = refs("13", "14")
	fakes.agent.queueErr = errors.New("claude exited with status 1")
	fakes.agent.accepts["14"] = true
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.EnqueueWorkflowName)

	if !env.IsWorkflowCompleted() {
		t.Fatal("workflow did not complete")
	}
	if err := env.GetWorkflowError(); err == nil || !strings.Contains(err.Error(), "queue issue o/app#13 (ticket 13)") || !strings.Contains(err.Error(), "claude exited with status 1") {
		t.Fatalf("workflow error = %v, want the queue error of issue o/app#13 (ticket 13)", err)
	}
	if len(fakes.tracker.reported()) != 0 {
		t.Fatalf("failures = %+v, want none for a transient error", fakes.tracker.reported())
	}
	if want := []string{"ticket-14 ticket.enqueued"}; !slices.Equal(fakes.events.targets(), want) {
		t.Fatalf("deliveries = %v, want %v", fakes.events.targets(), want)
	}
}

func TestEnqueue_AC6_動いているticket_workflowの番号をボードの問い合わせすべてに渡す(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.ready = refs("17")
	fakes.running.issues = []string{"15", "16"}
	fakes.agent.accepts["17"] = true
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.EnqueueWorkflowName)

	requireCompleted(t, env)
	for _, query := range []string{"ReadyTickets", "NotPlannedTickets", "NotPlannedCards", "WithdrawnTickets"} {
		if want := []string{"15", "16"}; !slices.Equal(fakes.tracker.argsOf(query), want) {
			t.Fatalf("%s received %v, want %v", query, fakes.tracker.argsOf(query), want)
		}
	}
	if want := []string{"17"}; !slices.Equal(fakes.agent.queued, want) {
		t.Fatalf("queued = %v, want %v", fakes.agent.queued, want)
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

func TestEnqueue_AC4_Ticketでないissueがnot_plannedで閉じられたらMarkNotPlannedだけを呼ぶ(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.notPlannedCards = refs("22", "23")
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.EnqueueWorkflowName)

	requireCompleted(t, env)
	for _, issue := range []string{"22", "23"} {
		if want := []string{"NotPlanned"}; !slices.Equal(fakes.tracker.statuses(issue), want) {
			t.Fatalf("marks of issue %s = %v, want %v", issue, fakes.tracker.statuses(issue), want)
		}
	}
	if len(fakes.agent.queued) != 0 || len(fakes.events.targets()) != 0 {
		t.Fatalf("queued = %v, deliveries = %v; want nothing", fakes.agent.queued, fakes.events.targets())
	}
}

func TestEnqueue_AC4_Ticketのissueがnot_plannedで閉じられたらticketにnot_plannedを送る(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.notPlannedTickets = refs("25", "26")
	fakes.running.issues = []string{"25", "26"}
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.EnqueueWorkflowName)

	requireCompleted(t, env)
	if want := []string{"ticket-25 ticket.not-planned", "ticket-26 ticket.not-planned"}; !slices.Equal(fakes.events.targets(), want) {
		t.Fatalf("deliveries = %v, want %v", fakes.events.targets(), want)
	}
	if want := []string{"", ""}; !slices.Equal(fakes.events.workflowTypes(), want) {
		t.Fatalf("workflow types = %v, want signals to running workflows only", fakes.events.workflowTypes())
	}
}

func TestEnqueue_AC4_開始前のチケットがWithdrawnTicketsならticketにwithdrawを送る(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.withdrawn = refs("28", "29")
	fakes.running.issues = []string{"28", "29"}
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.EnqueueWorkflowName)

	requireCompleted(t, env)
	if want := []string{"ticket-28 ticket.withdraw", "ticket-29 ticket.withdraw"}; !slices.Equal(fakes.events.targets(), want) {
		t.Fatalf("deliveries = %v, want %v", fakes.events.targets(), want)
	}
}

func TestEnqueue_AC4_MarkNotPlannedに失敗しても要対応にせず次のissueを続けてworkflowのエラーにする(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.notPlannedCards = refs("31", "32")
	fakes.tracker.ready = refs("33")
	fakes.tracker.markErrs[mark{issue: "31", status: "NotPlanned"}] = errors.New("gh: missing the project scope")
	fakes.agent.accepts["33"] = true
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.EnqueueWorkflowName)

	if !env.IsWorkflowCompleted() {
		t.Fatal("workflow did not complete")
	}
	if err := env.GetWorkflowError(); err == nil || !strings.Contains(err.Error(), "mark issue o/app#31 (ticket 31) as not planned on the board") || !strings.Contains(err.Error(), "missing the project scope") {
		t.Fatalf("workflow error = %v, want the failed mark of issue o/app#31 (ticket 31)", err)
	}
	if want := []string{"NotPlanned"}; !slices.Equal(fakes.tracker.statuses("32"), want) {
		t.Fatalf("marks of issue o/app#32 (ticket 32) = %v, want %v", fakes.tracker.statuses("32"), want)
	}
	if want := []string{"ticket-33 ticket.enqueued"}; !slices.Equal(fakes.events.targets(), want) {
		t.Fatalf("deliveries = %v, want %v", fakes.events.targets(), want)
	}
	if len(fakes.tracker.reported()) != 0 {
		t.Fatalf("failures = %+v, want no report", fakes.tracker.reported())
	}
}

func TestEnqueue_AC4_ticketへの通知に失敗しても要対応にせず次のissueを続けてworkflowのエラーにする(t *testing.T) {
	fakes := newFakes()
	fakes.tracker.notPlannedTickets = refs("34")
	fakes.tracker.withdrawn = refs("35")
	fakes.tracker.ready = refs("36")
	fakes.running.issues = []string{"34", "35"}
	fakes.events.deliverErrs["ticket-34"] = errors.New("temporal unavailable")
	fakes.events.deliverErrs["ticket-35"] = errors.New("temporal unavailable")
	fakes.agent.accepts["36"] = true
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.EnqueueWorkflowName)

	if !env.IsWorkflowCompleted() {
		t.Fatal("workflow did not complete")
	}
	err := env.GetWorkflowError()
	if err == nil || !strings.Contains(err.Error(), "ticket.not-planned to ticket-34") || !strings.Contains(err.Error(), "ticket.withdraw to ticket-35") {
		t.Fatalf("workflow error = %v, want both failed signals", err)
	}
	if want := []string{"ticket-36 ticket.enqueued"}; !slices.Equal(fakes.events.targets(), want) {
		t.Fatalf("deliveries = %v, want %v", fakes.events.targets(), want)
	}
	if len(fakes.tracker.reported()) != 0 {
		t.Fatalf("failures = %+v, want no report", fakes.tracker.reported())
	}
}

func TestEnqueue_AC4_2つのリポジトリの同じ番号のissueは別のチケットとして別のticket_workflowを始める(t *testing.T) {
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
	if want := []string{"ticket-3001 ticket.enqueued", "ticket-4001 ticket.enqueued"}; !slices.Equal(fakes.events.targets(), want) {
		t.Fatalf("deliveries = %v, want %v", fakes.events.targets(), want)
	}
	if want := []port.TicketRef{app, web}; !slices.Equal(fakes.events.tickets(), want) {
		t.Fatalf("delivered tickets = %+v, want %+v", fakes.events.tickets(), want)
	}
	if want := []string{"o/app#7", "o/web#7"}; !slices.Equal(fakes.events.memoIssues(), want) {
		t.Fatalf("memo issues = %v, want %v", fakes.events.memoIssues(), want)
	}
}

func TestEnqueue_AC4_キュー登録に動いているチケットの参照を渡す(t *testing.T) {
	fakes := newFakes()
	fakes.running.issues = []string{"15", "16"}
	fakes.tracker.waiting = refs("15")
	fakes.tracker.started = refs("16")
	fakes.tracker.ready = refs("17")
	fakes.agent.accepts["17"] = true
	env := newEnvironment(t, testSettings(), fakes)

	env.ExecuteWorkflow(factoryworkflow.EnqueueWorkflowName)

	requireCompleted(t, env)
	if len(fakes.agent.queueRuns) != 1 || !slices.Equal(fakes.agent.queueRuns[0], refs("15", "16")) {
		t.Fatalf("running tickets given to the queue agent = %+v, want %+v", fakes.agent.queueRuns, refs("15", "16"))
	}
	for _, query := range []string{"WaitingTickets", "StartedTickets"} {
		if want := []string{"15", "16"}; !slices.Equal(fakes.tracker.argsOf(query), want) {
			t.Fatalf("%s received %v, want %v", query, fakes.tracker.argsOf(query), want)
		}
	}
}
