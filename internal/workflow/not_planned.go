package workflow

import (
	"errors"
	"fmt"

	"github.com/hgsg11/paracell-factory/internal/domain/port"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

func (w Workflows) NotPlanned(ctx workflow.Context) error {
	var unstarted []port.TicketRef
	if err := workflow.ExecuteActivity(portContext(ctx), activities.NotPlannedUnstartedTickets).Get(ctx, &unstarted); err != nil {
		logRunFailure(ctx, "not planned", err)
		return err
	}
	var started []port.TicketRef
	if err := workflow.ExecuteActivity(portContext(ctx), activities.NotPlannedStartedTickets).Get(ctx, &started); err != nil {
		logRunFailure(ctx, "not planned", err)
		return err
	}
	logRun(ctx, "not planned", countResult(len(unstarted)+len(started), "no tickets closed as not planned", "tickets closed as not planned"),
		"unstarted", len(unstarted), "started", len(started))
	var failures []error
	for _, ticket := range unstarted {
		if err := dropNotPlanned(ctx, ticket); err != nil {
			logTicketFailure(ctx, ticket, "not planned failed", "failed", err)
			failures = append(failures, err)
		}
	}
	for _, ticket := range started {
		if err := abandonNotPlanned(ctx, ticket); err != nil {
			logTicketFailure(ctx, ticket, "not planned failed", "failed", err)
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func dropNotPlanned(ctx workflow.Context, ticket port.TicketRef) error {
	if err := drop(ctx, ticket); err != nil {
		return err
	}
	return markNotPlanned(ctx, ticket)
}

func markNotPlanned(ctx workflow.Context, ticket port.TicketRef) error {
	if err := mark(ctx, activities.MarkNotPlanned, ticket, "not planned"); err != nil {
		return err
	}
	logTicket(ctx, ticket, "ticket not planned", "marked")
	return nil
}

func abandonNotPlanned(ctx workflow.Context, ticket port.TicketRef) error {
	abandonErr := workflow.ExecuteActivity(singleAttemptContext(ctx), activities.AbandonTicket, ticket).Get(ctx, nil)
	if abandonErr == nil {
		logTicket(ctx, ticket, "ticket abandoned", "abandoned")
		return markNotPlanned(ctx, ticket)
	}
	logTicketFailure(ctx, ticket, "abandon failed", "failed", abandonErr)
	if err := workflow.ExecuteActivity(portContext(ctx), activities.ReportFailure, ticket, failureMessage(abandonErr)).Get(ctx, nil); err != nil {
		return fmt.Errorf("report the failure of %s: %w", describe(ticket), err)
	}
	logTicket(ctx, ticket, "failure reported", "reported")
	return nil
}

func failureMessage(err error) string {
	var applicationErr *temporal.ApplicationError
	if errors.As(err, &applicationErr) {
		return applicationErr.Message()
	}
	return err.Error()
}
