package workflow

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/hgsg11/paracell-factory/internal/domain/port"
	"github.com/hgsg11/paracell-factory/internal/workflow/event"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

type ticketRun struct {
	settings         Settings
	ticket           port.TicketRef
	workdir          string
	sessionID        string
	resumable        bool
	pullRequest      port.PullRequestLookup
	abandonRequested bool
	instructions     []string
	started          workflow.ReceiveChannel
	instruct         workflow.ReceiveChannel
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
		instruct:   workflow.GetSignalChannel(ctx, SignalInstruct),
		withdraw:   workflow.GetSignalChannel(ctx, SignalWithdraw),
		notPlanned: workflow.GetSignalChannel(ctx, SignalNotPlanned),
	}
	if err := workflow.SideEffect(ctx, func(workflow.Context) any { return uuid.NewString() }).Get(&run.sessionID); err != nil {
		return err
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

func (r *ticketRun) implement(ctx workflow.Context) error {
	if err := workflow.ExecuteActivity(portContext(ctx), activities.TicketWorkdir, r.ticket).Get(ctx, &r.workdir); err != nil {
		return fmt.Errorf("find the cell of %s: %w", describe(r.ticket), err)
	}
	if err := r.runAgent(ctx); err != nil || r.abandonRequested {
		return err
	}
	var lookup port.PullRequestLookup
	if err := workflow.ExecuteActivity(portContext(ctx), activities.FindPullRequest, r.workdir).Get(ctx, &lookup); err != nil {
		return fmt.Errorf("find the pull request of %s: %w", describe(r.ticket), err)
	}
	if !lookup.Found {
		return fmt.Errorf("%s: the agent finished without opening a pull request", describe(r.ticket))
	}
	r.pullRequest = lookup
	return r.mark(ctx, activities.MarkInReview, "in review")
}

func (r *ticketRun) review(ctx workflow.Context) error {
	for !r.abandonRequested {
		instructed := r.waitForPoll(ctx)
		if r.abandonRequested {
			return nil
		}
		if instructed {
			if err := r.runAgent(ctx); err != nil {
				return err
			}
			continue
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

func (r *ticketRun) waitForPoll(ctx workflow.Context) bool {
	timerCtx, cancelTimer := workflow.WithCancel(ctx)
	defer cancelTimer()
	instructed := false
	selector := workflow.NewSelector(ctx)
	selector.AddFuture(workflow.NewTimer(timerCtx, r.settings.ReviewPollInterval), func(workflow.Future) {})
	selector.AddReceive(r.instruct, func(channel workflow.ReceiveChannel, _ bool) {
		r.receiveInstruction(ctx, channel)
		instructed = true
	})
	selector.AddReceive(r.notPlanned, func(channel workflow.ReceiveChannel, _ bool) {
		channel.Receive(ctx, nil)
		r.abandonRequested = true
	})
	selector.Select(ctx)
	return instructed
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

func (r *ticketRun) runAgent(ctx workflow.Context) error {
	for {
		agentCtx, cancelAgent := workflow.WithCancel(ctx)
		future := r.startAgent(agentCtx)
		r.resumable = true
		interrupted := false
		var agentErr error
		selector := workflow.NewSelector(ctx)
		selector.AddFuture(future, func(done workflow.Future) {
			agentErr = done.Get(ctx, nil)
		})
		selector.AddReceive(r.instruct, func(channel workflow.ReceiveChannel, _ bool) {
			r.receiveInstruction(ctx, channel)
			interrupted = true
			cancelAgent()
		})
		selector.AddReceive(r.notPlanned, func(channel workflow.ReceiveChannel, _ bool) {
			channel.Receive(ctx, nil)
			r.abandonRequested = true
			interrupted = true
			cancelAgent()
		})
		selector.Select(ctx)
		cancelAgent()
		if interrupted {
			agentErr = future.Get(ctx, nil)
			if r.abandonRequested {
				return nil
			}
			if agentErr == nil || temporal.IsCanceledError(agentErr) {
				continue
			}
		}
		if agentErr != nil {
			return fmt.Errorf("agent for %s: %w", describe(r.ticket), agentErr)
		}
		r.instructions = nil
		return nil
	}
}

func (r *ticketRun) startAgent(ctx workflow.Context) workflow.Future {
	if !r.resumable {
		return workflow.ExecuteActivity(agentContext(ctx), activities.Implement, port.ImplementRequest{
			Workdir: r.workdir, Ticket: r.ticket, Model: r.settings.Model, SessionID: r.sessionID,
		})
	}
	return workflow.ExecuteActivity(agentContext(ctx), activities.Resume, port.ResumeRequest{
		Workdir: r.workdir, Ticket: r.ticket, Model: r.settings.Model, SessionID: r.sessionID,
		Instructions: r.instructions,
	})
}

func (r *ticketRun) receiveInstruction(ctx workflow.Context, channel workflow.ReceiveChannel) {
	var instruction string
	channel.Receive(ctx, &instruction)
	r.instructions = append(r.instructions, instruction)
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
