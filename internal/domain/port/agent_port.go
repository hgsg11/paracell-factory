package port

import (
	"context"
	"fmt"
)

type AgentPort interface {
	QueueTicket(ctx context.Context, request QueueRequest) (QueueReport, error)
	Implement(ctx context.Context, request ImplementRequest) (ImplementReport, error)
}

type QueueResult string

const (
	QueueResultQueued   QueueResult = "queued"
	QueueResultRejected QueueResult = "rejected"
	QueueResultDeferred QueueResult = "deferred"
)

func NewQueueResult(value string) (QueueResult, error) {
	switch result := QueueResult(value); result {
	case QueueResultQueued, QueueResultRejected, QueueResultDeferred:
		return result, nil
	default:
		return "", fmt.Errorf("unknown queue result %q", value)
	}
}

type QueueRequest struct {
	Ticket  TicketRef
	Running []TicketRef
}

type QueueReport struct {
	Result  QueueResult
	Message string
}

type ImplementRequest struct {
	Ticket  TicketRef
	Model   string
	Attempt int32
}

type ImplementReport struct {
	Message string
}
