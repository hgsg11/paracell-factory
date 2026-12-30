package workflow

import (
	"errors"
	"fmt"

	"github.com/hgsg11/paracell-factory/internal/domain/port"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

func (w Workflows) Implement(ctx workflow.Context, ticket port.TicketRef) error {
	logTicket(ctx, ticket, "implement started", "started")
	report, notPlanned, err := w.runAgent(ctx, ticket)
	if notPlanned {
		logTicket(ctx, ticket, "implement stopped", "not planned")
		return nil
	}
	if err != nil {
		failure := fmt.Errorf("agent for %s: %w", describe(ticket), err)
		if temporal.IsCanceledError(err) {
			logTicketFailure(ctx, ticket, "implement failed", "canceled", failure)
			return failure
		}
		return reportImplementFailure(ctx, ticket, "agent failed", failureMessage(err), failure)
	}
	var lookup port.PullRequestLookup
	if err := workflow.ExecuteActivity(portContext(ctx), activities.FindPullRequest, ticket).Get(ctx, &lookup); err != nil {
		failure := fmt.Errorf("find the pull request of %s: %w", describe(ticket), err)
		logTicketFailure(ctx, ticket, "implement failed", "failed", failure)
		return failure
	}
	if !lookup.Found {
		logTicket(ctx, ticket, "pull request found", "not found")
		message := noPullRequestMessage(report.Message)
		return reportImplementFailure(ctx, ticket, "no pull request", message, fmt.Errorf("%s: %s", describe(ticket), message))
	}
	logTicket(ctx, ticket, "pull request found", "found", "pullRequest", fmt.Sprintf("%s#%d", lookup.Repository, lookup.Number))
	if err := mark(ctx, activities.MarkInReview, ticket, "in review"); err != nil {
		logTicketFailure(ctx, ticket, "implement failed", "failed", err)
		return err
	}
	logTicket(ctx, ticket, "ticket in review", "marked")
	return nil
}

func noPullRequestMessage(lastMessage string) string {
	if lastMessage == "" {
		return "the agent finished without opening a pull request and without a last message"
	}
	return "the agent finished without opening a pull request. Its last message:\n" + lastMessage
}

func reportImplementFailure(ctx workflow.Context, ticket port.TicketRef, result string, message string, failure error) error {
	logTicketFailure(ctx, ticket, "implement failed", result, failure)
	if err := workflow.ExecuteActivity(portContext(ctx), activities.ReportFailure, ticket, message).Get(ctx, nil); err != nil {
		reportErr := fmt.Errorf("report the failure of %s: %w", describe(ticket), err)
		logTicketFailure(ctx, ticket, "failure report failed", "failed", reportErr)
		return errors.Join(failure, reportErr)
	}
	logTicket(ctx, ticket, "failure reported", "reported")
	return failure
}

func (w Workflows) runAgent(ctx workflow.Context, ticket port.TicketRef) (port.ImplementReport, bool, error) {
	agentCtx, cancelAgent := workflow.WithCancel(ctx)
	defer cancelAgent()
	request := port.ImplementRequest{Ticket: ticket, Model: w.Settings.Model}
	agent := workflow.ExecuteActivity(agentContext(agentCtx), activities.Implement, request)
	for {
		finished := w.waitForAgent(ctx, agent)
		if finished {
			var report port.ImplementReport
			if err := agent.Get(ctx, &report); err != nil {
				return port.ImplementReport{}, false, err
			}
			return report, false, nil
		}
		var notPlanned bool
		if err := workflow.ExecuteActivity(pollContext(ctx), activities.ClosedAsNotPlanned, ticket).Get(ctx, &notPlanned); err != nil {
			logTicketWarning(ctx, ticket, "not planned check failed", "failed", err)
			continue
		}
		if notPlanned {
			cancelAgent()
			// Wait until the agent has stopped, whatever it ended with.
			_ = agent.Get(ctx, nil)
			return port.ImplementReport{}, true, nil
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
