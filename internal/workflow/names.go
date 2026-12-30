package workflow

import (
	"fmt"

	"github.com/hgsg11/paracell-factory/internal/domain/port"
)

const (
	EnqueueWorkflowName    = "enqueue"
	DispatchWorkflowName   = "dispatch"
	ImplementWorkflowName  = "implement"
	FinishWorkflowName     = "finish"
	WithdrawWorkflowName   = "withdraw"
	NotPlannedWorkflowName = "not-planned"

	EnqueueWorkflowID    = "enqueue"
	DispatchWorkflowID   = "dispatch"
	FinishWorkflowID     = "finish"
	WithdrawWorkflowID   = "withdraw"
	NotPlannedWorkflowID = "not-planned"

	implementWorkflowIDPrefix = "implement-"

	// ImplementMemoIssue is the memo key of an implement-<id> workflow that
	// holds its issue as <owner>/<repo>#<number>.
	ImplementMemoIssue = "issue"
)

// ImplementWorkflowID is the ID of the implement workflow of a ticket. Only
// one runs per ticket at a time.
func ImplementWorkflowID(id string) string {
	return implementWorkflowIDPrefix + id
}

func IssueReference(ticket port.TicketRef) string {
	return fmt.Sprintf("%s#%d", ticket.Repository, ticket.Number)
}

func describe(ticket port.TicketRef) string {
	return fmt.Sprintf("issue %s (ticket %s)", IssueReference(ticket), ticket.ID)
}
