package factory

import (
	"context"

	"github.com/hgsg11/paracell-factory/internal/domain/port"
	factoryworkflow "github.com/hgsg11/paracell-factory/internal/workflow"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/interceptor"
	"go.temporal.io/sdk/workflow"
)

const (
	WorkflowStartedEvent  = "workflow started"
	WorkflowFinishedEvent = "workflow finished"
	ActivityEvent         = "activity"
	resultStarted         = "started"
	resultCompleted       = "completed"
	resultFailed          = "failed"
)

// LoggingInterceptor writes a line when a workflow starts and ends and one
// line for every attempt of an activity, so that no workflow or activity
// writes its own log. The workflow lines go through the replay-safe workflow
// logger, which writes nothing while a workflow replays.
type LoggingInterceptor struct {
	interceptor.WorkerInterceptorBase
}

var _ interceptor.WorkerInterceptor = &LoggingInterceptor{}

// Interceptors returns the interceptors every factory worker runs with.
func Interceptors() []interceptor.WorkerInterceptor {
	return []interceptor.WorkerInterceptor{&LoggingInterceptor{}}
}

func (*LoggingInterceptor) InterceptWorkflow(_ workflow.Context, next interceptor.WorkflowInboundInterceptor) interceptor.WorkflowInboundInterceptor {
	return &workflowLogging{WorkflowInboundInterceptorBase: interceptor.WorkflowInboundInterceptorBase{Next: next}}
}

func (*LoggingInterceptor) InterceptActivity(_ context.Context, next interceptor.ActivityInboundInterceptor) interceptor.ActivityInboundInterceptor {
	return &activityLogging{ActivityInboundInterceptorBase: interceptor.ActivityInboundInterceptorBase{Next: next}}
}

type workflowLogging struct {
	interceptor.WorkflowInboundInterceptorBase
}

func (w *workflowLogging) ExecuteWorkflow(ctx workflow.Context, in *interceptor.ExecuteWorkflowInput) (any, error) {
	info := workflow.GetInfo(ctx)
	keyvals := append([]any{"workflow", info.WorkflowExecution.ID, "workflowType", info.WorkflowType.Name}, ticketKeyvals(in.Args)...)
	logger := workflow.GetLogger(ctx)
	logger.Info(WorkflowStartedEvent, append([]any{"result", resultStarted}, keyvals...)...)
	result, err := w.Next.ExecuteWorkflow(ctx, in)
	if err != nil {
		logger.Error(WorkflowFinishedEvent, append([]any{"result", resultFailed, "error", err}, keyvals...)...)
		return result, err
	}
	logger.Info(WorkflowFinishedEvent, append([]any{"result", resultCompleted}, keyvals...)...)
	return result, nil
}

type activityLogging struct {
	interceptor.ActivityInboundInterceptorBase
}

func (a *activityLogging) ExecuteActivity(ctx context.Context, in *interceptor.ExecuteActivityInput) (any, error) {
	result, err := a.Next.ExecuteActivity(ctx, in)
	info := activity.GetInfo(ctx)
	keyvals := append([]any{"workflow", info.WorkflowExecution.ID, "activity", info.ActivityType.Name, "attempt", info.Attempt}, ticketKeyvals(in.Args)...)
	logger := activity.GetLogger(ctx)
	if err != nil {
		logger.Error(ActivityEvent, append([]any{"result", resultFailed, "error", err}, keyvals...)...)
		return result, err
	}
	if result != nil {
		keyvals = append(keyvals, "output", result)
	}
	logger.Info(ActivityEvent, append([]any{"result", resultCompleted}, keyvals...)...)
	return result, nil
}

// ticketKeyvals returns the ticket and issue of the first argument that
// carries a ticket, and nothing when no argument does.
func ticketKeyvals(args []any) []any {
	for _, arg := range args {
		if ticket, found := ticketOf(arg); found {
			return []any{"ticket", ticket.ID, "issue", factoryworkflow.IssueReference(ticket)}
		}
	}
	return nil
}

func ticketOf(arg any) (port.TicketRef, bool) {
	switch value := arg.(type) {
	case port.TicketRef:
		return value, true
	case port.QueueRequest:
		return value.Ticket, true
	case port.ImplementRequest:
		return value.Ticket, true
	default:
		return port.TicketRef{}, false
	}
}
