package workflow

import (
	"github.com/hgsg11/paracell-factory/internal/domain/port"
	"go.temporal.io/sdk/workflow"
)

func runKeyvals(ctx workflow.Context, result string, keyvals []any) []any {
	return append([]any{"result", result, "workflow", workflow.GetInfo(ctx).WorkflowExecution.ID}, keyvals...)
}

func ticketKeyvals(ctx workflow.Context, ticket port.TicketRef, result string, keyvals []any) []any {
	return runKeyvals(ctx, result, append([]any{"ticket", ticket.ID, "issue", IssueReference(ticket)}, keyvals...))
}

func logRun(ctx workflow.Context, event string, result string, keyvals ...any) {
	workflow.GetLogger(ctx).Info(event, runKeyvals(ctx, result, keyvals)...)
}

func logRunFailure(ctx workflow.Context, event string, err error) {
	workflow.GetLogger(ctx).Error(event, runKeyvals(ctx, "failed", []any{"error", err})...)
}

func logTicket(ctx workflow.Context, ticket port.TicketRef, event string, result string, keyvals ...any) {
	workflow.GetLogger(ctx).Info(event, ticketKeyvals(ctx, ticket, result, keyvals)...)
}

func logTicketWarning(ctx workflow.Context, ticket port.TicketRef, event string, result string, err error) {
	workflow.GetLogger(ctx).Warn(event, ticketKeyvals(ctx, ticket, result, []any{"error", err})...)
}

func logTicketFailure(ctx workflow.Context, ticket port.TicketRef, event string, result string, err error) {
	workflow.GetLogger(ctx).Error(event, ticketKeyvals(ctx, ticket, result, []any{"error", err})...)
}

func countResult(count int, none string, some string) string {
	if count == 0 {
		return none
	}
	return some
}
