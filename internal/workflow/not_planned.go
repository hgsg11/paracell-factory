package workflow

import (
	"errors"
	"fmt"

	"github.com/hgsg11/paracell-factory/internal/domain/port"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

// NotPlanned ends each ticket whose issue was closed as not planned and moves
// its card to the not-planned column: a ticket not started yet is dropped
// from the paracell queue, and a started one is abandoned. A failed abandon
// is reported on the issue, and the ticket is tried again once a person
// removes the failure label.
func (w Workflows) NotPlanned(ctx workflow.Context) error {
	var unstarted []port.TicketRef
	if err := workflow.ExecuteActivity(portContext(ctx), activities.NotPlannedUnstartedTickets).Get(ctx, &unstarted); err != nil {
		return err
	}
	var started []port.TicketRef
	if err := workflow.ExecuteActivity(portContext(ctx), activities.NotPlannedStartedTickets).Get(ctx, &started); err != nil {
		return err
	}
	var failures []error
	for _, ticket := range unstarted {
		if err := dropNotPlanned(ctx, ticket); err != nil {
			failures = append(failures, err)
		}
	}
	for _, ticket := range started {
		if err := abandonNotPlanned(ctx, ticket); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func dropNotPlanned(ctx workflow.Context, ticket port.TicketRef) error {
	if err := drop(ctx, ticket); err != nil {
		return err
	}
	return mark(ctx, activities.MarkNotPlanned, ticket, "not planned")
}

func abandonNotPlanned(ctx workflow.Context, ticket port.TicketRef) error {
	abandonErr := workflow.ExecuteActivity(singleAttemptContext(ctx), activities.AbandonTicket, ticket).Get(ctx, nil)
	if abandonErr == nil {
		return mark(ctx, activities.MarkNotPlanned, ticket, "not planned")
	}
	if err := workflow.ExecuteActivity(portContext(ctx), activities.ReportFailure, ticket, failureMessage(abandonErr)).Get(ctx, nil); err != nil {
		return fmt.Errorf("report the failure of %s: %w", describe(ticket), err)
	}
	return nil
}

func failureMessage(err error) string {
	var applicationErr *temporal.ApplicationError
	if errors.As(err, &applicationErr) {
		return applicationErr.Message()
	}
	return err.Error()
}
