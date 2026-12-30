package activity

import (
	"context"
	"fmt"
	"time"

	"github.com/hgsg11/paracell-factory/internal/domain/port"
	"go.temporal.io/sdk/activity"
)

type Activities struct {
	Paracell          port.ParacellPort
	TicketTracker     port.TicketTrackerPort
	CodeReview        port.CodeReviewPort
	Agent             port.AgentPort
	HeartbeatInterval time.Duration
}

func (a *Activities) StartTicket(ctx context.Context, ticket port.TicketRef) error {
	return a.Paracell.StartTicket(ctx, ticket)
}

func (a *Activities) FinishTicket(ctx context.Context, ticket port.TicketRef) error {
	return a.Paracell.FinishTicket(ctx, ticket)
}

func (a *Activities) AbandonTicket(ctx context.Context, ticket port.TicketRef) error {
	return a.Paracell.AbandonTicket(ctx, ticket)
}

func (a *Activities) DropTicket(ctx context.Context, ticket port.TicketRef) error {
	return a.Paracell.DropTicket(ctx, ticket)
}

func (a *Activities) ReadyTickets(ctx context.Context) ([]port.TicketRef, error) {
	return a.TicketTracker.ReadyTickets(ctx)
}

func (a *Activities) QueuedTickets(ctx context.Context) ([]port.TicketRef, error) {
	return a.TicketTracker.QueuedTickets(ctx)
}

func (a *Activities) ImplementingTickets(ctx context.Context) ([]port.TicketRef, error) {
	return a.TicketTracker.ImplementingTickets(ctx)
}

func (a *Activities) InReviewTickets(ctx context.Context) ([]port.TicketRef, error) {
	return a.TicketTracker.InReviewTickets(ctx)
}

func (a *Activities) WithdrawnTickets(ctx context.Context) ([]port.TicketRef, error) {
	return a.TicketTracker.WithdrawnTickets(ctx)
}

func (a *Activities) NotPlannedUnstartedTickets(ctx context.Context) ([]port.TicketRef, error) {
	return a.TicketTracker.NotPlannedUnstartedTickets(ctx)
}

func (a *Activities) NotPlannedStartedTickets(ctx context.Context) ([]port.TicketRef, error) {
	return a.TicketTracker.NotPlannedStartedTickets(ctx)
}

func (a *Activities) ClosedAsNotPlanned(ctx context.Context, ticket port.TicketRef) (bool, error) {
	return a.TicketTracker.ClosedAsNotPlanned(ctx, ticket)
}

func (a *Activities) MarkQueued(ctx context.Context, ticket port.TicketRef) error {
	return a.TicketTracker.MarkQueued(ctx, ticket)
}

func (a *Activities) MarkImplementing(ctx context.Context, ticket port.TicketRef) error {
	return a.TicketTracker.MarkImplementing(ctx, ticket)
}

func (a *Activities) MarkInReview(ctx context.Context, ticket port.TicketRef) error {
	return a.TicketTracker.MarkInReview(ctx, ticket)
}

func (a *Activities) MarkDone(ctx context.Context, ticket port.TicketRef) error {
	return a.TicketTracker.MarkDone(ctx, ticket)
}

func (a *Activities) MarkNotPlanned(ctx context.Context, ticket port.TicketRef) error {
	return a.TicketTracker.MarkNotPlanned(ctx, ticket)
}

func (a *Activities) ReportFailure(ctx context.Context, ticket port.TicketRef, message string) error {
	return a.TicketTracker.ReportFailure(ctx, ticket, message)
}

func (a *Activities) FindPullRequest(ctx context.Context, ticket port.TicketRef) (port.PullRequestLookup, error) {
	return a.CodeReview.FindPullRequest(ctx, ticket)
}

func (a *Activities) MergedPullRequest(ctx context.Context, ticket port.TicketRef) (port.PullRequestLookup, error) {
	return a.CodeReview.MergedPullRequest(ctx, ticket)
}

func (a *Activities) QueueTicket(ctx context.Context, request port.QueueRequest) (port.QueueReport, error) {
	logAgentStarted(ctx, "queue agent", request.Ticket)
	report, err := whileHeartbeating(ctx, a.HeartbeatInterval, func(ctx context.Context) (port.QueueReport, error) {
		return a.Agent.QueueTicket(ctx, request)
	})
	logAgentFinished(ctx, "queue agent", request.Ticket, string(report.Result), err)
	return report, err
}

func (a *Activities) Implement(ctx context.Context, request port.ImplementRequest) (port.ImplementReport, error) {
	request.Attempt = activity.GetInfo(ctx).Attempt
	logAgentStarted(ctx, "implementation agent", request.Ticket)
	report, err := whileHeartbeating(ctx, a.HeartbeatInterval, func(ctx context.Context) (port.ImplementReport, error) {
		return a.Agent.Implement(ctx, request)
	})
	logAgentFinished(ctx, "implementation agent", request.Ticket, "finished", err, "message", report.Message)
	return report, err
}

func ticketKeyvals(ctx context.Context, ticket port.TicketRef) []any {
	info := activity.GetInfo(ctx)
	return []any{"workflow", info.WorkflowExecution.ID, "ticket", ticket.ID, "issue", fmt.Sprintf("%s#%d", ticket.Repository, ticket.Number), "attempt", info.Attempt}
}

func logAgentStarted(ctx context.Context, agent string, ticket port.TicketRef) {
	activity.GetLogger(ctx).Info(agent+" started", append([]any{"result", "started"}, ticketKeyvals(ctx, ticket)...)...)
}

func logAgentFinished(ctx context.Context, agent string, ticket port.TicketRef, result string, err error, keyvals ...any) {
	keyvals = append(ticketKeyvals(ctx, ticket), keyvals...)
	if err != nil {
		activity.GetLogger(ctx).Error(agent+" finished", append([]any{"result", "failed", "error", err}, keyvals...)...)
		return
	}
	activity.GetLogger(ctx).Info(agent+" finished", append([]any{"result", result}, keyvals...)...)
}

type agentOutcome[T any] struct {
	value T
	err   error
}

func whileHeartbeating[T any](ctx context.Context, interval time.Duration, run func(context.Context) (T, error)) (T, error) {
	done := make(chan agentOutcome[T], 1)
	go func() {
		value, err := run(ctx)
		done <- agentOutcome[T]{value: value, err: err}
	}()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case outcome := <-done:
			return outcome.value, outcome.err
		case <-ticker.C:
			activity.RecordHeartbeat(ctx)
		}
	}
}
