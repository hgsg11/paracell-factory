package port

import "context"

type CodeReviewPort interface {
	// FindPullRequest returns the open pull request of the ticket.
	FindPullRequest(ctx context.Context, ticket TicketRef) (PullRequestLookup, error)
	// MergedPullRequest returns a merged pull request of the ticket.
	MergedPullRequest(ctx context.Context, ticket TicketRef) (PullRequestLookup, error)
}

type PullRequestLookup struct {
	Found      bool
	Repository string
	Number     int
}
