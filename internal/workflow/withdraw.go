package workflow

import (
	"errors"
	"fmt"

	"github.com/hgsg11/paracell-factory/internal/domain/port"
	"go.temporal.io/sdk/workflow"
)

func (w Workflows) Withdraw(ctx workflow.Context) error {
	var withdrawn []port.TicketRef
	if err := workflow.ExecuteActivity(portContext(ctx), activities.WithdrawnTickets).Get(ctx, &withdrawn); err != nil {
		logRunFailure(ctx, "withdraw", err)
		return err
	}
	logRun(ctx, "withdraw", countResult(len(withdrawn), "no withdrawn tickets", "withdrawn tickets"), "withdrawn", len(withdrawn))
	var failures []error
	for _, ticket := range withdrawn {
		if err := drop(ctx, ticket); err != nil {
			logTicketFailure(ctx, ticket, "withdraw failed", "failed", err)
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func drop(ctx workflow.Context, ticket port.TicketRef) error {
	if err := workflow.ExecuteActivity(portContext(ctx), activities.DropTicket, ticket).Get(ctx, nil); err != nil {
		return fmt.Errorf("dequeue %s: %w", describe(ticket), err)
	}
	logTicket(ctx, ticket, "ticket dequeued", "dequeued")
	return nil
}
