package port

import "context"

type ParacellPort interface {
	StartTicket(ctx context.Context, ticket TicketRef) error
	TicketWorkdir(ticket TicketRef) string
	FinishTicket(ctx context.Context, ticket TicketRef) error
	AbandonTicket(ctx context.Context, ticket TicketRef) error
	DropTicket(ctx context.Context, ticket TicketRef) error
}
