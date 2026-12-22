package workflow

import (
	"fmt"
	"strings"

	"github.com/hgsg11/paracell-factory/internal/domain/port"
)

const (
	EnqueueWorkflowName      = "enqueue"
	DispatchWorkflowName     = "dispatch"
	DispatchTickWorkflowName = "dispatch-tick"
	TicketWorkflowName       = "ticket"

	EnqueueWorkflowID      = "enqueue"
	DispatchWorkflowID     = "dispatch"
	DispatchTickWorkflowID = "dispatch-tick"

	EventTicketEnqueued    = "ticket.enqueued"
	EventTicketStarted     = "ticket.started"
	EventTicketFinished    = "ticket.finished"
	EventDispatchRequested = "dispatch.requested"
	SignalInstruct         = "ticket.instruct"
	SignalWithdraw         = "ticket.withdraw"
	SignalNotPlanned       = "ticket.not-planned"
	ticketWorkflowIDPrefix = "ticket-"

	// TicketMemoIssue is the memo key of a ticket-<id> workflow that holds
	// its issue as <owner>/<repo>#<number>.
	TicketMemoIssue = "issue"
)

func TicketWorkflowID(id string) string {
	return ticketWorkflowIDPrefix + id
}

func TicketID(workflowID string) (string, bool) {
	return strings.CutPrefix(workflowID, ticketWorkflowIDPrefix)
}

func IssueReference(ticket port.TicketRef) string {
	return fmt.Sprintf("%s#%d", ticket.Repository, ticket.Number)
}

func describe(ticket port.TicketRef) string {
	return fmt.Sprintf("issue %s (ticket %s)", IssueReference(ticket), ticket.ID)
}
