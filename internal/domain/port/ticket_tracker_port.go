package port

import "context"

// TicketTrackerPort reads and writes the board. The board is the only record
// of a ticket's status: each query answers from the board alone.
type TicketTrackerPort interface {
	// ReadyTickets returns the tickets to queue, oldest first.
	ReadyTickets(ctx context.Context) ([]TicketRef, error)
	// QueuedTickets returns the queued tickets to start, in board order.
	QueuedTickets(ctx context.Context) ([]TicketRef, error)
	// ImplementingTickets returns every ticket in implementation.
	ImplementingTickets(ctx context.Context) ([]TicketRef, error)
	// InReviewTickets returns the tickets whose pull request is in review.
	InReviewTickets(ctx context.Context) ([]TicketRef, error)
	// MergedTickets returns the merged tickets whose Cell to finish: those
	// whose issue closed recently enough.
	MergedTickets(ctx context.Context) ([]TicketRef, error)
	// WithdrawnTickets returns the tickets a person took off the queue.
	WithdrawnTickets(ctx context.Context) ([]TicketRef, error)
	// NotPlannedUnstartedTickets returns the tickets closed as not planned
	// before they were started.
	NotPlannedUnstartedTickets(ctx context.Context) ([]TicketRef, error)
	// NotPlannedStartedTickets returns the tickets closed as not planned
	// after they were started, except those that carry the failure label.
	NotPlannedStartedTickets(ctx context.Context) ([]TicketRef, error)
	// ClosedAsNotPlanned reports whether the ticket's issue is closed as not
	// planned.
	ClosedAsNotPlanned(ctx context.Context, ticket TicketRef) (bool, error)
	MarkQueued(ctx context.Context, ticket TicketRef) error
	MarkImplementing(ctx context.Context, ticket TicketRef) error
	MarkInReview(ctx context.Context, ticket TicketRef) error
	MarkDone(ctx context.Context, ticket TicketRef) error
	MarkNotPlanned(ctx context.Context, ticket TicketRef) error
	ReportFailure(ctx context.Context, ticket TicketRef, message string) error
}
