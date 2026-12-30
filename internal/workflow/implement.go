package workflow

import (
	"fmt"

	"github.com/hgsg11/paracell-factory/internal/domain/port"
	"go.temporal.io/sdk/workflow"
)

// Implement runs the implementation agent in the Cell of a started ticket
// until it opens a pull request, and then moves the card to the in-review
// column. While the agent runs, it reads the issue every
// NotPlannedPollInterval; once the issue is closed as not planned, it stops
// the agent and ends without moving the card. It keeps no state: everything
// it needs follows from the ticket.
func (w Workflows) Implement(ctx workflow.Context, ticket port.TicketRef) error {
	notPlanned, err := w.runAgent(ctx, ticket)
	if err != nil || notPlanned {
		return err
	}
	var lookup port.PullRequestLookup
	if err := workflow.ExecuteActivity(portContext(ctx), activities.FindPullRequest, ticket).Get(ctx, &lookup); err != nil {
		return fmt.Errorf("find the pull request of %s: %w", describe(ticket), err)
	}
	if !lookup.Found {
		return fmt.Errorf("%s: the agent finished without opening a pull request", describe(ticket))
	}
	return mark(ctx, activities.MarkInReview, ticket, "in review")
}

// runAgent runs the agent and reports whether it was stopped because the
// issue was closed as not planned.
func (w Workflows) runAgent(ctx workflow.Context, ticket port.TicketRef) (bool, error) {
	agentCtx, cancelAgent := workflow.WithCancel(ctx)
	defer cancelAgent()
	request := port.ImplementRequest{Ticket: ticket, Model: w.Settings.Model}
	agent := workflow.ExecuteActivity(agentContext(agentCtx), activities.Implement, request)
	for {
		finished := w.waitForAgent(ctx, agent)
		if finished {
			if err := agent.Get(ctx, nil); err != nil {
				return false, fmt.Errorf("agent for %s: %w", describe(ticket), err)
			}
			return false, nil
		}
		var notPlanned bool
		if err := workflow.ExecuteActivity(pollContext(ctx), activities.ClosedAsNotPlanned, ticket).Get(ctx, &notPlanned); err != nil {
			workflow.GetLogger(ctx).Warn("could not read whether the issue was closed as not planned", "ticket", ticket.ID, "issue", IssueReference(ticket), "error", err)
			continue
		}
		if notPlanned {
			cancelAgent()
			// Wait until the agent has stopped, whatever it ended with.
			_ = agent.Get(ctx, nil)
			return true, nil
		}
	}
}

// waitForAgent waits for the agent or one poll interval and reports whether
// the agent has finished.
func (w Workflows) waitForAgent(ctx workflow.Context, agent workflow.Future) bool {
	timerCtx, cancelTimer := workflow.WithCancel(ctx)
	defer cancelTimer()
	finished := false
	selector := workflow.NewSelector(ctx)
	selector.AddFuture(agent, func(workflow.Future) { finished = true })
	selector.AddFuture(workflow.NewTimer(timerCtx, w.Settings.NotPlannedPollInterval), func(workflow.Future) {})
	selector.Select(ctx)
	return finished
}
