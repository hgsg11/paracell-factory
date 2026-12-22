package workflow

import (
	"context"
	"errors"
	"fmt"

	"github.com/hgsg11/paracell-factory/internal/domain/port"
	"github.com/hgsg11/paracell-factory/internal/workflow/event"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

type ticketRun struct {
	settings         Settings
	ticket           port.TicketRef
	pullRequest      port.PullRequestLookup
	abandonRequested bool
	started          workflow.ReceiveChannel
	withdraw         workflow.ReceiveChannel
	notPlanned       workflow.ReceiveChannel
}

func (w Workflows) Ticket(ctx workflow.Context, start event.Event) error {
	ticket, err := port.NewTicketRef(start.Ticket.ID, start.Ticket.Repository, start.Ticket.Number)
	if err != nil {
		return fmt.Errorf("start the ticket workflow: %w", err)
	}
	run := &ticketRun{
		settings:   w.Settings,
		ticket:     ticket,
		started:    workflow.GetSignalChannel(ctx, EventTicketStarted),
		withdraw:   workflow.GetSignalChannel(ctx, SignalWithdraw),
		notPlanned: workflow.GetSignalChannel(ctx, SignalNotPlanned),
	}
	if err := run.mark(ctx, activities.MarkQueued, "queued"); err != nil {
		return err
	}
	if err := publish(ctx, EventDispatchRequested, ticket); err != nil {
		return err
	}
	return run.runUntilFinished(ctx)
}

func (r *ticketRun) runUntilFinished(ctx workflow.Context) error {
	started, err := r.waitForStart(ctx)
	if err != nil {
		return err
	}
	if started {
		if err := r.develop(ctx); err != nil {
			return err
		}
	}
	return publish(ctx, EventTicketFinished, r.ticket)
}

func (r *ticketRun) waitForStart(ctx workflow.Context) (bool, error) {
	started := false
	var stepErr error
	selector := workflow.NewSelector(ctx)
	selector.AddReceive(r.started, func(channel workflow.ReceiveChannel, _ bool) {
		channel.Receive(ctx, nil)
		started = true
		stepErr = r.mark(ctx, activities.MarkImplementing, "implementing")
	})
	selector.AddReceive(r.withdraw, func(channel workflow.ReceiveChannel, _ bool) {
		channel.Receive(ctx, nil)
		stepErr = r.drop(ctx)
	})
	selector.AddReceive(r.notPlanned, func(channel workflow.ReceiveChannel, _ bool) {
		channel.Receive(ctx, nil)
		if stepErr = r.drop(ctx); stepErr != nil {
			return
		}
		stepErr = r.mark(ctx, activities.MarkNotPlanned, "not planned")
	})
	selector.Select(ctx)
	return started, stepErr
}

func (r *ticketRun) develop(ctx workflow.Context) error {
	if err := r.implement(ctx); err != nil {
		return err
	}
	if !r.abandonRequested {
		if err := r.review(ctx); err != nil {
			return err
		}
	}
	if r.abandonRequested {
		return r.abandon(ctx)
	}
	return nil
}

func (r *ticketRun) drop(ctx workflow.Context) error {
	if err := workflow.ExecuteActivity(portContext(ctx), activities.DropTicket, r.ticket).Get(ctx, nil); err != nil {
		return fmt.Errorf("dequeue %s: %w", describe(r.ticket), err)
	}
	return nil
}

// implement runs the implement workflow of the ticket and moves the card to
// in review once it returns the pull request. A not-planned signal cancels it
// and asks for an abandon.
func (r *ticketRun) implement(ctx workflow.Context) error {
	childCtx, cancelChild := workflow.WithCancel(ctx)
	defer cancelChild()
	childCtx = workflow.WithChildOptions(childCtx, workflow.ChildWorkflowOptions{
		WorkflowID:          ImplementWorkflowID(r.ticket.ID),
		WaitForCancellation: true,
	})
	child := workflow.ExecuteChildWorkflow(childCtx, ImplementWorkflowName, r.ticket)
	var lookup port.PullRequestLookup
	var childErr error
	selector := workflow.NewSelector(ctx)
	selector.AddFuture(child, func(done workflow.Future) {
		childErr = done.Get(ctx, &lookup)
	})
	selector.AddReceive(r.notPlanned, func(channel workflow.ReceiveChannel, _ bool) {
		channel.Receive(ctx, nil)
		r.abandonRequested = true
		cancelChild()
	})
	selector.Select(ctx)
	if r.abandonRequested {
		// Wait until the agent has stopped; the abandon follows whatever the
		// canceled workflow ended with.
		_ = child.Get(ctx, nil)
		return nil
	}
	if childErr != nil {
		return fmt.Errorf("implement %s: %w", describe(r.ticket), childErr)
	}
	r.pullRequest = lookup
	return r.mark(ctx, activities.MarkInReview, "in review")
}

func (r *ticketRun) review(ctx workflow.Context) error {
	for !r.abandonRequested {
		r.waitForPoll(ctx)
		if r.abandonRequested {
			return nil
		}
		var state port.PullRequestState
		if err := workflow.ExecuteActivity(portContext(ctx), activities.PullRequestState, r.pullRequest.Repository, r.pullRequest.Number).Get(ctx, &state); err != nil {
			return fmt.Errorf("read pull request %s#%d of %s: %w", r.pullRequest.Repository, r.pullRequest.Number, describe(r.ticket), err)
		}
		switch state {
		case port.PullRequestMerged:
			return r.complete(ctx)
		case port.PullRequestClosed:
			r.abandonRequested = true
		}
	}
	return nil
}

func (r *ticketRun) waitForPoll(ctx workflow.Context) {
	timerCtx, cancelTimer := workflow.WithCancel(ctx)
	defer cancelTimer()
	selector := workflow.NewSelector(ctx)
	selector.AddFuture(workflow.NewTimer(timerCtx, r.settings.ReviewPollInterval), func(workflow.Future) {})
	selector.AddReceive(r.notPlanned, func(channel workflow.ReceiveChannel, _ bool) {
		channel.Receive(ctx, nil)
		r.abandonRequested = true
	})
	selector.Select(ctx)
}

func (r *ticketRun) complete(ctx workflow.Context) error {
	if err := workflow.ExecuteActivity(portContext(ctx), activities.FinishTicket, r.ticket).Get(ctx, nil); err != nil {
		return fmt.Errorf("finish %s: %w", describe(r.ticket), err)
	}
	return r.mark(ctx, activities.MarkDone, "done")
}

func (r *ticketRun) abandon(ctx workflow.Context) error {
	for {
		abandonErr := workflow.ExecuteActivity(singleAttemptContext(ctx), activities.AbandonTicket, r.ticket).Get(ctx, nil)
		if abandonErr == nil {
			return r.mark(ctx, activities.MarkNotPlanned, "not planned")
		}
		if err := workflow.ExecuteActivity(portContext(ctx), activities.ReportFailure, r.ticket, failureMessage(abandonErr)).Get(ctx, nil); err != nil {
			return fmt.Errorf("report the failure of %s: %w", describe(r.ticket), err)
		}
		if err := r.waitForFailureCleared(ctx); err != nil {
			return err
		}
	}
}

func (r *ticketRun) waitForFailureCleared(ctx workflow.Context) error {
	for {
		if err := workflow.Sleep(ctx, r.settings.FailurePollInterval); err != nil {
			return err
		}
		var failed bool
		if err := workflow.ExecuteActivity(portContext(ctx), activities.HasFailure, r.ticket).Get(ctx, &failed); err != nil {
			return fmt.Errorf("read the failure label of %s: %w", describe(r.ticket), err)
		}
		if !failed {
			return nil
		}
	}
}

func (r *ticketRun) mark(ctx workflow.Context, mark func(context.Context, port.TicketRef) error, stage string) error {
	if err := workflow.ExecuteActivity(portContext(ctx), mark, r.ticket).Get(ctx, nil); err != nil {
		return fmt.Errorf("mark %s as %s on the board: %w", describe(r.ticket), stage, err)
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
