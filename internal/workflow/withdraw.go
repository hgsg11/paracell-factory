package workflow

import (
	"errors"
	"fmt"

	"github.com/hgsg11/paracell-factory/internal/domain/port"
	"go.temporal.io/sdk/workflow"
)

// Withdraw drops from the paracell queue each ticket whose card a person
// moved back out of the queue. It leaves the card where the person put it.
func (w Workflows) Withdraw(ctx workflow.Context) error {
	var withdrawn []port.TicketRef
	if err := workflow.ExecuteActivity(portContext(ctx), activities.WithdrawnTickets).Get(ctx, &withdrawn); err != nil {
		return err
	}
	var failures []error
	for _, ticket := range withdrawn {
		if err := drop(ctx, ticket); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func drop(ctx workflow.Context, ticket port.TicketRef) error {
	if err := workflow.ExecuteActivity(portContext(ctx), activities.DropTicket, ticket).Get(ctx, nil); err != nil {
		return fmt.Errorf("dequeue %s: %w", describe(ticket), err)
	}
	return nil
}
