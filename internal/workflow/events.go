package workflow

import (
	"github.com/hgsg11/paracell-factory/internal/domain/port"
	"github.com/hgsg11/paracell-factory/internal/workflow/event"
	"go.temporal.io/sdk/workflow"
)

func deliveries(published event.Event) []event.Delivery {
	ticketTarget := event.Delivery{
		WorkflowID: TicketWorkflowID(published.Ticket.ID), WorkflowType: TicketWorkflowName, Signal: published.Name, Event: published,
		Memo: map[string]string{TicketMemoIssue: IssueReference(published.Ticket)},
	}
	dispatchTarget := event.Delivery{WorkflowID: DispatchWorkflowID, WorkflowType: DispatchWorkflowName, Signal: published.Name, Event: published}
	switch published.Name {
	case EventTicketEnqueued, EventTicketStarted:
		return []event.Delivery{ticketTarget}
	case EventTicketFinished, EventDispatchRequested:
		return []event.Delivery{dispatchTarget}
	default:
		return nil
	}
}

func publish(ctx workflow.Context, name string, ticket port.TicketRef) error {
	return workflow.ExecuteActivity(portContext(ctx), activities.Publish, deliveries(event.Event{Name: name, Ticket: ticket})).Get(ctx, nil)
}

func signalRunningTicket(ctx workflow.Context, name string, ticket port.TicketRef) error {
	delivery := event.Delivery{WorkflowID: TicketWorkflowID(ticket.ID), Signal: name, Event: event.Event{Name: name, Ticket: ticket}}
	return workflow.ExecuteActivity(portContext(ctx), activities.Publish, []event.Delivery{delivery}).Get(ctx, nil)
}
