package event

import (
	"context"

	"github.com/hgsg11/paracell-factory/internal/domain/port"
)

type Port interface {
	Deliver(ctx context.Context, delivery Delivery) error
}

type Event struct {
	Name   string
	Ticket port.TicketRef
}

// Delivery sends Event to WorkflowID with Signal. A non-empty WorkflowType
// starts the workflow when it is not running, and Memo is the memo of the
// workflow it starts.
type Delivery struct {
	WorkflowID   string
	WorkflowType string
	Signal       string
	Event        Event
	Memo         map[string]string
}
