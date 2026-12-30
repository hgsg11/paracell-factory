package workflow

import (
	"errors"
	"fmt"

	"github.com/hgsg11/paracell-factory/internal/domain/port"
	"go.temporal.io/sdk/workflow"
)

func (w Workflows) Finish(ctx workflow.Context) error {
	var inReview []port.TicketRef
	if err := workflow.ExecuteActivity(portContext(ctx), activities.InReviewTickets).Get(ctx, &inReview); err != nil {
		return err
	}
	var failures []error
	for _, ticket := range inReview {
		if err := finishIfMerged(ctx, ticket); err != nil {
			failures = append(failures, err)
		}
	}
	var merged []port.TicketRef
	if err := workflow.ExecuteActivity(portContext(ctx), activities.MergedTickets).Get(ctx, &merged); err != nil {
		return errors.Join(append(failures, err)...)
	}
	for _, ticket := range merged {
		if err := finishTicket(ctx, ticket); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func finishIfMerged(ctx workflow.Context, ticket port.TicketRef) error {
	var merged port.PullRequestLookup
	if err := workflow.ExecuteActivity(portContext(ctx), activities.MergedPullRequest, ticket).Get(ctx, &merged); err != nil {
		return fmt.Errorf("find the merged pull request of %s: %w", describe(ticket), err)
	}
	if !merged.Found {
		return nil
	}
	if err := finishTicket(ctx, ticket); err != nil {
		return err
	}
	return mark(ctx, activities.MarkDone, ticket, "done")
}

// finishTicket runs paracell done for the ticket. A ticket already finished
// is finished again without an error, so a merged card may be passed on
// every run.
func finishTicket(ctx workflow.Context, ticket port.TicketRef) error {
	if err := workflow.ExecuteActivity(portContext(ctx), activities.FinishTicket, ticket).Get(ctx, nil); err != nil {
		return fmt.Errorf("finish %s: %w", describe(ticket), err)
	}
	return nil
}
