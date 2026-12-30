package workflow

import (
	"context"
	"errors"
	"fmt"

	"github.com/hgsg11/paracell-factory/internal/domain/port"
	"go.temporal.io/sdk/workflow"
)

// Enqueue has the queue agent queue each ready ticket in paracell and moves
// the card of each queued one to the queued column.
func (w Workflows) Enqueue(ctx workflow.Context) error {
	var readyTickets []port.TicketRef
	if err := workflow.ExecuteActivity(portContext(ctx), activities.ReadyTickets).Get(ctx, &readyTickets); err != nil {
		return err
	}
	if len(readyTickets) == 0 {
		return nil
	}
	running, err := runningTickets(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, ticket := range readyTickets {
		if err := w.enqueueTicket(ctx, ticket, running); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// runningTickets returns the tickets on the board that paracell holds, queued
// or started, so that the queue agent can match paracell's ticket IDs to
// issues.
func runningTickets(ctx workflow.Context) ([]port.TicketRef, error) {
	var running []port.TicketRef
	for _, query := range []func(context.Context) ([]port.TicketRef, error){activities.QueuedTickets, activities.ImplementingTickets, activities.InReviewTickets} {
		var tickets []port.TicketRef
		if err := workflow.ExecuteActivity(portContext(ctx), query).Get(ctx, &tickets); err != nil {
			return nil, err
		}
		running = append(running, tickets...)
	}
	return running, nil
}

func (w Workflows) enqueueTicket(ctx workflow.Context, ticket port.TicketRef, running []port.TicketRef) error {
	var report port.QueueReport
	request := port.QueueRequest{Ticket: ticket, Running: running}
	if err := workflow.ExecuteActivity(agentContext(ctx), activities.QueueTicket, request).Get(ctx, &report); err != nil {
		return fmt.Errorf("queue %s: %w", describe(ticket), err)
	}
	switch report.Result {
	case port.QueueResultQueued:
		return mark(ctx, activities.MarkQueued, ticket, "queued")
	case port.QueueResultRejected:
		return workflow.ExecuteActivity(portContext(ctx), activities.ReportFailure, ticket, report.Message).Get(ctx, nil)
	case port.QueueResultDeferred:
		return nil
	default:
		return fmt.Errorf("queue %s: unknown queue result %q", describe(ticket), report.Result)
	}
}

func mark(ctx workflow.Context, moveCard func(context.Context, port.TicketRef) error, ticket port.TicketRef, stage string) error {
	if err := workflow.ExecuteActivity(portContext(ctx), moveCard, ticket).Get(ctx, nil); err != nil {
		return fmt.Errorf("mark %s as %s on the board: %w", describe(ticket), stage, err)
	}
	return nil
}
