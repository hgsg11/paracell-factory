package paracellcli

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/hgsg11/paracell-factory/internal/adapter/command"
	"github.com/hgsg11/paracell-factory/internal/domain/port"
)

type Runner interface {
	Output(ctx context.Context, command command.Command) (string, error)
}

type Adapter struct {
	Runner Runner
	Root   string
}

var _ port.ParacellPort = Adapter{}

// Each method passes only the ticket ID to paracell, which takes any non-empty
// string as a ticket.

func (a Adapter) StartTicket(ctx context.Context, ticket port.TicketRef) error {
	return a.run(ctx, "start ticket "+ticket.ID, "start", ticket.ID, "--headless")
}

func (a Adapter) TicketWorkdir(ticket port.TicketRef) string {
	return filepath.Join(a.Root, ".paracell", "cells", ticket.ID)
}

func (a Adapter) FinishTicket(ctx context.Context, ticket port.TicketRef) error {
	return a.run(ctx, "finish ticket "+ticket.ID, "done", ticket.ID)
}

func (a Adapter) AbandonTicket(ctx context.Context, ticket port.TicketRef) error {
	return a.run(ctx, "abandon ticket "+ticket.ID, "abandon", ticket.ID)
}

func (a Adapter) DropTicket(ctx context.Context, ticket port.TicketRef) error {
	return a.run(ctx, "dequeue ticket "+ticket.ID, "dequeue", ticket.ID)
}

func (a Adapter) run(ctx context.Context, purpose string, args ...string) error {
	if _, err := a.Runner.Output(ctx, command.Command{Dir: a.Root, Name: "paracell", Args: args}); err != nil {
		return fmt.Errorf("%s: %w", purpose, err)
	}
	return nil
}
