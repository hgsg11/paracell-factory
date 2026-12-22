package workflow

import (
	"fmt"

	"github.com/hgsg11/paracell-factory/internal/domain/port"
	"go.temporal.io/sdk/workflow"
)

// Implement runs the implementation agent in the Cell of a started ticket
// until it opens a pull request, and returns that pull request. It keeps no
// state: everything it needs follows from the ticket.
func (w Workflows) Implement(ctx workflow.Context, ticket port.TicketRef) (port.PullRequestLookup, error) {
	var workdir string
	if err := workflow.ExecuteActivity(portContext(ctx), activities.TicketWorkdir, ticket).Get(ctx, &workdir); err != nil {
		return port.PullRequestLookup{}, fmt.Errorf("find the cell of %s: %w", describe(ticket), err)
	}
	request := port.ImplementRequest{Workdir: workdir, Ticket: ticket, Model: w.Settings.Model}
	if err := workflow.ExecuteActivity(agentContext(ctx), activities.Implement, request).Get(ctx, nil); err != nil {
		return port.PullRequestLookup{}, fmt.Errorf("agent for %s: %w", describe(ticket), err)
	}
	var lookup port.PullRequestLookup
	if err := workflow.ExecuteActivity(portContext(ctx), activities.FindPullRequest, workdir).Get(ctx, &lookup); err != nil {
		return port.PullRequestLookup{}, fmt.Errorf("find the pull request of %s: %w", describe(ticket), err)
	}
	if !lookup.Found {
		return port.PullRequestLookup{}, fmt.Errorf("%s: the agent finished without opening a pull request", describe(ticket))
	}
	return lookup, nil
}
