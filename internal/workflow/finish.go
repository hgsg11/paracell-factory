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
		logRunFailure(ctx, "finish", err)
		return err
	}
	logRun(ctx, "finish", countResult(len(inReview), "no tickets in review", "tickets in review"), "inReview", len(inReview))
	var failures []error
	for _, ticket := range inReview {
		if err := finishIfMerged(ctx, ticket); err != nil {
			logTicketFailure(ctx, ticket, "finish failed", "failed", err)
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
	if err := mark(ctx, activities.MarkDone, ticket, "done"); err != nil {
		return err
	}
	logTicket(ctx, ticket, "ticket finished", "done", "pullRequest", fmt.Sprintf("%s#%d", merged.Repository, merged.Number))
	return nil
}
