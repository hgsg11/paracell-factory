package workflow

import (
	"errors"
	"fmt"

	"github.com/hgsg11/paracell-factory/internal/domain/port"
	"go.temporal.io/sdk/workflow"
)

// Finish finishes each ticket in review whose pull request is merged: it runs
// paracell done and moves the card to the done column. It does nothing to the
// others, so a card whose pull request was closed without a merge stays in
// review.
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
	if err := workflow.ExecuteActivity(portContext(ctx), activities.FinishTicket, ticket).Get(ctx, nil); err != nil {
		return fmt.Errorf("finish %s: %w", describe(ticket), err)
	}
	return mark(ctx, activities.MarkDone, ticket, "done")
}
