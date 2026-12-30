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
		logRunFailure(ctx, "dispatch", err)
		return err
	}
	var queued []port.TicketRef
	if err := workflow.ExecuteActivity(portContext(ctx), activities.QueuedTickets).Get(ctx, &queued); err != nil {
		logRunFailure(ctx, "dispatch", err)
		return err
	}
	free := max(w.Settings.MaxImplementing-len(implementing), 0)
	logRun(ctx, "dispatch", dispatchResult(free, len(queued)), "implementing", len(implementing), "queued", len(queued), "free", free)
	var failures []error
	for _, ticket := range queued {
		if free <= 0 {
			logTicket(ctx, ticket, "start skipped", "no free slot", "limit", w.Settings.MaxImplementing)
			continue
		}
		if err := workflow.ExecuteActivity(singleAttemptContext(ctx), activities.StartTicket, ticket).Get(ctx, nil); err != nil {
			logTicketWarning(ctx, ticket, "start skipped", "not started", err)
			continue
		}
		free--
		logTicket(ctx, ticket, "ticket started", "started")
		if err := mark(ctx, activities.MarkImplementing, ticket, "implementing"); err != nil {
			logTicketFailure(ctx, ticket, "dispatch failed", "failed", err)
			failures = append(failures, err)
			continue
		}
		if err := startImplement(ctx, ticket); err != nil {
			logTicketFailure(ctx, ticket, "dispatch failed", "failed", err)
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func dispatchResult(free int, queued int) string {
	switch {
	case queued == 0:
		return "no queued tickets"
	case free == 0:
		return "no free slot"
	default:
		return "queued tickets"
	}
}

func startImplement(ctx workflow.Context, ticket port.TicketRef) error {
	childCtx := workflow.WithChildOptions(ctx, implementOptions(ticket))
	child := workflow.ExecuteChildWorkflow(childCtx, ImplementWorkflowName, ticket)
	err := child.GetChildWorkflowExecution().Get(ctx, nil)
	var alreadyStarted *temporal.ChildWorkflowExecutionAlreadyStartedError
	if errors.As(err, &alreadyStarted) {
		logTicket(ctx, ticket, "implement workflow started", "already running")
		return nil
	}
	if err != nil {
		return fmt.Errorf("start the implement workflow of %s: %w", describe(ticket), err)
	}
	logTicket(ctx, ticket, "implement workflow started", "started", "implementWorkflow", ImplementWorkflowID(ticket.ID))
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
