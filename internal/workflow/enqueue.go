package workflow

import (
	"errors"
	"fmt"

	"github.com/hgsg11/paracell-factory/internal/domain/port"
	"go.temporal.io/sdk/workflow"
)

func (w Workflows) Enqueue(ctx workflow.Context) error {
	var running []string
	if err := workflow.ExecuteActivity(portContext(ctx), activities.RunningTickets).Get(ctx, &running); err != nil {
		return err
	}
	var notPlannedCards []port.TicketRef
	if err := workflow.ExecuteActivity(portContext(ctx), activities.NotPlannedCards, running).Get(ctx, &notPlannedCards); err != nil {
		return err
	}
	var notPlannedTickets []port.TicketRef
	if err := workflow.ExecuteActivity(portContext(ctx), activities.NotPlannedTickets, running).Get(ctx, &notPlannedTickets); err != nil {
		return err
	}
	var withdrawnTickets []port.TicketRef
	if err := workflow.ExecuteActivity(portContext(ctx), activities.WithdrawnTickets, running).Get(ctx, &withdrawnTickets); err != nil {
		return err
	}
	var readyTickets []port.TicketRef
	if err := workflow.ExecuteActivity(portContext(ctx), activities.ReadyTickets, running).Get(ctx, &readyTickets); err != nil {
		return err
	}
	var failures []error
	for _, ticket := range notPlannedCards {
		if err := workflow.ExecuteActivity(portContext(ctx), activities.MarkNotPlanned, ticket).Get(ctx, nil); err != nil {
			failures = append(failures, fmt.Errorf("mark %s as not planned on the board: %w", describe(ticket), err))
		}
	}
	for _, ticket := range notPlannedTickets {
		if err := signalRunningTicket(ctx, SignalNotPlanned, ticket); err != nil {
			failures = append(failures, err)
		}
	}
	for _, ticket := range withdrawnTickets {
		if err := signalRunningTicket(ctx, SignalWithdraw, ticket); err != nil {
			failures = append(failures, err)
		}
	}
	if len(readyTickets) == 0 {
		return errors.Join(failures...)
	}
	runningRefs, err := w.runningTicketRefs(ctx, running)
	if err != nil {
		return errors.Join(append(failures, err)...)
	}
	for _, ticket := range readyTickets {
		if err := w.enqueueTicket(ctx, ticket, runningRefs); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// runningTicketRefs returns the tickets on the board among the running ones,
// so that the queue agent can match paracell's ticket IDs to issues.
func (w Workflows) runningTicketRefs(ctx workflow.Context, running []string) ([]port.TicketRef, error) {
	var waiting []port.TicketRef
	if err := workflow.ExecuteActivity(portContext(ctx), activities.WaitingTickets, running).Get(ctx, &waiting); err != nil {
		return nil, err
	}
	var started []port.TicketRef
	if err := workflow.ExecuteActivity(portContext(ctx), activities.StartedTickets, running).Get(ctx, &started); err != nil {
		return nil, err
	}
	return append(waiting, started...), nil
}

func (w Workflows) enqueueTicket(ctx workflow.Context, ticket port.TicketRef, running []port.TicketRef) error {
	var report port.QueueReport
	request := port.QueueRequest{Ticket: ticket, Running: running}
	if err := workflow.ExecuteActivity(agentContext(ctx), activities.QueueTicket, request).Get(ctx, &report); err != nil {
		return fmt.Errorf("queue %s: %w", describe(ticket), err)
	}
	switch report.Result {
	case port.QueueResultQueued:
		return publish(ctx, EventTicketEnqueued, ticket)
	case port.QueueResultRejected:
		return workflow.ExecuteActivity(portContext(ctx), activities.ReportFailure, ticket, report.Message).Get(ctx, nil)
	case port.QueueResultDeferred:
		return nil
	default:
		return fmt.Errorf("queue %s: unknown queue result %q", describe(ticket), report.Result)
	}
}
