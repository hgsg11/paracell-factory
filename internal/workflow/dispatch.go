package workflow

import (
	"errors"
	"fmt"

	"github.com/hgsg11/paracell-factory/internal/domain/port"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

func (w Workflows) Dispatch(ctx workflow.Context) error {
	var implementing []port.TicketRef
	if err := workflow.ExecuteActivity(portContext(ctx), activities.ImplementingTickets).Get(ctx, &implementing); err != nil {
		return err
	}
	var queued []port.TicketRef
	if err := workflow.ExecuteActivity(portContext(ctx), activities.QueuedTickets).Get(ctx, &queued); err != nil {
		return err
	}
	free := max(w.Settings.MaxImplementing-len(implementing), 0)
	var failures []error
	for _, ticket := range queued {
		if free <= 0 {
			break
		}
		if err := workflow.ExecuteActivity(singleAttemptContext(ctx), activities.StartTicket, ticket).Get(ctx, nil); err != nil {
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

func startImplement(ctx workflow.Context, ticket port.TicketRef) error {
	childCtx := workflow.WithChildOptions(ctx, implementOptions(ticket))
	child := workflow.ExecuteChildWorkflow(childCtx, ImplementWorkflowName, ticket)
	err := child.GetChildWorkflowExecution().Get(ctx, nil)
	var alreadyStarted *temporal.ChildWorkflowExecutionAlreadyStartedError
	if errors.As(err, &alreadyStarted) {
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
