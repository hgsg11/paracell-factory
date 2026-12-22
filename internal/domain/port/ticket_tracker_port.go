package port

import "context"

// TicketTrackerPort reads and writes the board. running holds the IDs of the
// tickets the factory is working on.
type TicketTrackerPort interface {
	ReadyTickets(ctx context.Context, running []string) ([]TicketRef, error)
	WaitingTickets(ctx context.Context, running []string) ([]TicketRef, error)
	StartedTickets(ctx context.Context, running []string) ([]TicketRef, error)
	WithdrawnTickets(ctx context.Context, running []string) ([]TicketRef, error)
	NotPlannedTickets(ctx context.Context, running []string) ([]TicketRef, error)
	NotPlannedCards(ctx context.Context, running []string) ([]TicketRef, error)
	HasFailure(ctx context.Context, ticket TicketRef) (bool, error)
	MarkQueued(ctx context.Context, ticket TicketRef) error
	MarkImplementing(ctx context.Context, ticket TicketRef) error
	MarkInReview(ctx context.Context, ticket TicketRef) error
	MarkDone(ctx context.Context, ticket TicketRef) error
	MarkNotPlanned(ctx context.Context, ticket TicketRef) error
	ReportFailure(ctx context.Context, ticket TicketRef, message string) error
}
