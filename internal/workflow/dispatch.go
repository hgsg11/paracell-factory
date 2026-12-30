package workflow

import (
	"errors"
	"fmt"

	"github.com/hgsg11/paracell-factory/internal/domain/port"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

// Dispatch starts as many queued tickets as there are free slots, in the
// order of the queued column. A free slot is the limit minus the cards in the
// implementing column. For each one it runs paracell start, moves the card to
// the implementing column, and starts the ticket's implement workflow, which
// it neither waits for nor remembers.
func (w Workflows) Dispatch(ctx workflow.Context) error {
	var implementing []port.TicketRef
	if err := workflow.ExecuteActivity(portContext(ctx), activities.ImplementingTickets).Get(ctx, &implementing); err != nil {
		return err
	}
	free := w.Settings.MaxImplementing - len(implementing)
	if free <= 0 {
		return nil
	}
	var queued []port.TicketRef
	if err := workflow.ExecuteActivity(portContext(ctx), activities.QueuedTickets).Get(ctx, &queued); err != nil {
		return err
	}
	var failures []error
	for _, ticket := range queued {
		if free <= 0 {
			break
		}
		if err := workflow.ExecuteActivity(singleAttemptContext(ctx), activities.StartTicket, ticket).Get(ctx, nil); err != nil {
			workflow.GetLogger(ctx).Warn("ticket was not started", "ticket", ticket.ID, "issue", IssueReference(ticket), "error", err)
			continue
		}
		free--
		if err := mark(ctx, activities.MarkImplementing, ticket, "implementing"); err != nil {
			failures = append(failures, err)
			continue
		}
		if err := startImplement(ctx, ticket); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// startImplement starts the implement workflow of the ticket on its own: it
// waits only until the workflow has started, and the workflow keeps running
// after dispatch ends. The workflow ID keeps a second one from starting while
// the first runs.
func startImplement(ctx workflow.Context, ticket port.TicketRef) error {
	childCtx := workflow.WithChildOptions(ctx, implementOptions(ticket))
	child := workflow.ExecuteChildWorkflow(childCtx, ImplementWorkflowName, ticket)
	err := child.GetChildWorkflowExecution().Get(ctx, nil)
	var alreadyStarted *temporal.ChildWorkflowExecutionAlreadyStartedError
	if errors.As(err, &alreadyStarted) {
		workflow.GetLogger(ctx).Info("implement workflow is already running", "ticket", ticket.ID, "issue", IssueReference(ticket))
		return nil
	}
	if err != nil {
		return fmt.Errorf("start the implement workflow of %s: %w", describe(ticket), err)
	}
	return nil
}

// implementOptions abandons the implement workflow when dispatch ends, so
// that it runs on its own, and puts the issue in its memo so that a person can
// tell the issue in temporal workflow list.
func implementOptions(ticket port.TicketRef) workflow.ChildWorkflowOptions {
	return workflow.ChildWorkflowOptions{
		WorkflowID:        ImplementWorkflowID(ticket.ID),
		ParentClosePolicy: enumspb.PARENT_CLOSE_POLICY_ABANDON,
		Memo:              map[string]any{ImplementMemoIssue: IssueReference(ticket)},
	}
}
