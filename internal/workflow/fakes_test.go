package workflow_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/hgsg11/paracell-factory/internal/activity"
	"github.com/hgsg11/paracell-factory/internal/domain/port"
	factoryworkflow "github.com/hgsg11/paracell-factory/internal/workflow"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
)

type fakeParacell struct {
	mu          sync.Mutex
	startErrs   map[string]error
	finishErr   error
	finishErrs  map[string]error
	abandonErrs []error
	dropErrs    map[string]error
	started     []string
	finished    []string
	abandoned   []string
	dropped     []string
}

func (p *fakeParacell) StartTicket(_ context.Context, ticket port.TicketRef) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.started = append(p.started, ticket.ID)
	return p.startErrs[ticket.ID]
}

func (p *fakeParacell) FinishTicket(_ context.Context, ticket port.TicketRef) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.finished = append(p.finished, ticket.ID)
	if err := p.finishErrs[ticket.ID]; err != nil {
		return err
	}
	return p.finishErr
}

func (p *fakeParacell) AbandonTicket(_ context.Context, ticket port.TicketRef) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.abandoned = append(p.abandoned, ticket.ID)
	if len(p.abandonErrs) == 0 {
		return nil
	}
	err := p.abandonErrs[0]
	p.abandonErrs = p.abandonErrs[1:]
	return err
}

func (p *fakeParacell) DropTicket(_ context.Context, ticket port.TicketRef) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.dropped = append(p.dropped, ticket.ID)
	return p.dropErrs[ticket.ID]
}

type failureReport struct {
	issue   string
	message string
}

type mark struct {
	issue  string
	status string
}

type fakeTracker struct {
	mu                  sync.Mutex
	ready               []port.TicketRef
	queued              []port.TicketRef
	implementing        []port.TicketRef
	inReview            []port.TicketRef
	merged              []port.TicketRef
	mergedErr           error
	withdrawn           []port.TicketRef
	notPlannedUnstarted []port.TicketRef
	notPlannedStarted   []port.TicketRef
	closedAsNotPlanned  map[string]bool
	closedCheckErr      error
	closedChecks        int
	queries             []string
	marks               []mark
	markErrs            map[mark]error
	failures            []failureReport
	reportErr           error
}

func (t *fakeTracker) ReadyTickets(context.Context) ([]port.TicketRef, error) {
	return t.answer("ReadyTickets", func() []port.TicketRef { return t.ready }), nil
}

func (t *fakeTracker) QueuedTickets(context.Context) ([]port.TicketRef, error) {
	return t.answer("QueuedTickets", func() []port.TicketRef { return t.queued }), nil
}

func (t *fakeTracker) ImplementingTickets(context.Context) ([]port.TicketRef, error) {
	return t.answer("ImplementingTickets", func() []port.TicketRef { return t.implementing }), nil
}

func (t *fakeTracker) InReviewTickets(context.Context) ([]port.TicketRef, error) {
	return t.answer("InReviewTickets", func() []port.TicketRef { return t.inReview }), nil
}

func (t *fakeTracker) MergedTickets(context.Context) ([]port.TicketRef, error) {
	merged := t.answer("MergedTickets", func() []port.TicketRef { return t.merged })
	if t.mergedErr != nil {
		return nil, t.mergedErr
	}
	return merged, nil
}

func (t *fakeTracker) WithdrawnTickets(context.Context) ([]port.TicketRef, error) {
	return t.answer("WithdrawnTickets", func() []port.TicketRef { return t.withdrawn }), nil
}

func (t *fakeTracker) NotPlannedUnstartedTickets(context.Context) ([]port.TicketRef, error) {
	return t.answer("NotPlannedUnstartedTickets", func() []port.TicketRef { return t.notPlannedUnstarted }), nil
}

func (t *fakeTracker) NotPlannedStartedTickets(context.Context) ([]port.TicketRef, error) {
	return t.answer("NotPlannedStartedTickets", func() []port.TicketRef { return t.notPlannedStarted }), nil
}

func (t *fakeTracker) answer(query string, configured func() []port.TicketRef) []port.TicketRef {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.queries = append(t.queries, query)
	return slices.Clone(configured())
}

func (t *fakeTracker) askedQueries() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.queries)
}

func (t *fakeTracker) ClosedAsNotPlanned(_ context.Context, ticket port.TicketRef) (bool, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.closedChecks++
	if t.closedCheckErr != nil {
		return false, t.closedCheckErr
	}
	return t.closedAsNotPlanned[ticket.ID], nil
}

func (t *fakeTracker) closeAsNotPlanned(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.closedAsNotPlanned[id] = true
}

func (t *fakeTracker) MarkQueued(_ context.Context, ticket port.TicketRef) error {
	return t.record(ticket.ID, "Queued")
}

func (t *fakeTracker) MarkImplementing(_ context.Context, ticket port.TicketRef) error {
	return t.record(ticket.ID, "Implementing")
}

func (t *fakeTracker) MarkInReview(_ context.Context, ticket port.TicketRef) error {
	return t.record(ticket.ID, "InReview")
}

func (t *fakeTracker) MarkDone(_ context.Context, ticket port.TicketRef) error {
	return t.record(ticket.ID, "Done")
}

func (t *fakeTracker) MarkNotPlanned(_ context.Context, ticket port.TicketRef) error {
	return t.record(ticket.ID, "NotPlanned")
}

func (t *fakeTracker) record(issue string, status string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.markErrs[mark{issue: issue, status: status}]; err != nil {
		return err
	}
	t.marks = append(t.marks, mark{issue: issue, status: status})
	return nil
}

func (t *fakeTracker) ReportFailure(_ context.Context, ticket port.TicketRef, message string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.reportErr != nil {
		return t.reportErr
	}
	t.failures = append(t.failures, failureReport{issue: ticket.ID, message: message})
	return nil
}

func (t *fakeTracker) reported() []failureReport {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.failures)
}

func (t *fakeTracker) statuses(issue string) []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	var statuses []string
	for _, recorded := range t.marks {
		if recorded.issue == issue {
			statuses = append(statuses, recorded.status)
		}
	}
	return statuses
}

func (t *fakeTracker) allMarks() []mark {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.marks)
}

type fakeCodeReview struct {
	mu        sync.Mutex
	lookup    port.PullRequestLookup
	lookupErr error
	merged    map[string]port.PullRequestLookup
	mergedErr error
	asked     []string
}

func (c *fakeCodeReview) FindPullRequest(context.Context, port.TicketRef) (port.PullRequestLookup, error) {
	return c.lookup, c.lookupErr
}

func (c *fakeCodeReview) MergedPullRequest(_ context.Context, ticket port.TicketRef) (port.PullRequestLookup, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.asked = append(c.asked, ticket.ID)
	if c.mergedErr != nil {
		return port.PullRequestLookup{}, c.mergedErr
	}
	return c.merged[ticket.ID], nil
}

type fakeAgent struct {
	mu          sync.Mutex
	accepts     map[string]bool
	queueReport port.QueueReport
	queueErr    error
	failures    int
	lastMessage string
	onImplement func(ctx context.Context) error
	queued      []string
	queueRuns   [][]port.TicketRef
	implements  []port.ImplementRequest
}

func (a *fakeAgent) QueueTicket(_ context.Context, request port.QueueRequest) (port.QueueReport, error) {
	issue := request.Ticket.ID
	a.mu.Lock()
	a.queued = append(a.queued, issue)
	a.queueRuns = append(a.queueRuns, request.Running)
	a.mu.Unlock()
	if a.accepts[issue] {
		return port.QueueReport{Result: port.QueueResultQueued}, nil
	}
	return a.queueReport, a.queueErr
}

func (a *fakeAgent) Implement(ctx context.Context, request port.ImplementRequest) (port.ImplementReport, error) {
	a.mu.Lock()
	a.implements = append(a.implements, request)
	hook := a.onImplement
	a.mu.Unlock()
	if hook != nil {
		return port.ImplementReport{}, hook(ctx)
	}
	return a.nextResult()
}

func (a *fakeAgent) nextResult() (port.ImplementReport, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.failures > 0 {
		a.failures--
		return port.ImplementReport{}, errors.New("implementation agent ended with the last message:\nI could not run gh\n\nclaude exited with status 1")
	}
	return port.ImplementReport{Message: a.lastMessage}, nil
}

type factoryFakes struct {
	paracell   *fakeParacell
	tracker    *fakeTracker
	codeReview *fakeCodeReview
	agent      *fakeAgent
}

func newFakes() factoryFakes {
	return factoryFakes{
		paracell:   &fakeParacell{startErrs: map[string]error{}, finishErrs: map[string]error{}, dropErrs: map[string]error{}},
		tracker:    &fakeTracker{closedAsNotPlanned: map[string]bool{}, markErrs: map[mark]error{}},
		codeReview: &fakeCodeReview{merged: map[string]port.PullRequestLookup{}},
		agent:      &fakeAgent{accepts: map[string]bool{}},
	}
}

func testSettings() factoryworkflow.Settings {
	return factoryworkflow.Settings{MaxImplementing: 3, Model: "opus", NotPlannedPollInterval: time.Minute}
}

type loggedEvent struct {
	level   string
	event   string
	keyvals map[string]any
}

type recordingLogger struct {
	mu     sync.Mutex
	events []loggedEvent
}

func (l *recordingLogger) Debug(string, ...any) {}

func (l *recordingLogger) Info(msg string, keyvals ...any) { l.record("INFO", msg, keyvals) }

func (l *recordingLogger) Warn(msg string, keyvals ...any) { l.record("WARN", msg, keyvals) }

func (l *recordingLogger) Error(msg string, keyvals ...any) { l.record("ERROR", msg, keyvals) }

func (l *recordingLogger) record(level string, msg string, keyvals []any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	values := map[string]any{}
	for i := 0; i+1 < len(keyvals); i += 2 {
		values[fmt.Sprint(keyvals[i])] = keyvals[i+1]
	}
	l.events = append(l.events, loggedEvent{level: level, event: msg, keyvals: values})
}

func (l *recordingLogger) named(event string) []loggedEvent {
	l.mu.Lock()
	defer l.mu.Unlock()
	var named []loggedEvent
	for _, logged := range l.events {
		if logged.event == event {
			named = append(named, logged)
		}
	}
	return named
}

func newEnvironment(t *testing.T, settings factoryworkflow.Settings, fakes factoryFakes) *testsuite.TestWorkflowEnvironment {
	t.Helper()
	return newLoggedEnvironment(t, settings, fakes, &recordingLogger{})
}

func newLoggedEnvironment(t *testing.T, settings factoryworkflow.Settings, fakes factoryFakes, logger *recordingLogger) *testsuite.TestWorkflowEnvironment {
	t.Helper()
	var suite testsuite.WorkflowTestSuite
	suite.SetLogger(logger)
	env := suite.NewTestWorkflowEnvironment()
	flows := factoryworkflow.Workflows{Settings: settings}
	env.RegisterWorkflowWithOptions(flows.Enqueue, workflow.RegisterOptions{Name: factoryworkflow.EnqueueWorkflowName})
	env.RegisterWorkflowWithOptions(flows.Dispatch, workflow.RegisterOptions{Name: factoryworkflow.DispatchWorkflowName})
	env.RegisterWorkflowWithOptions(flows.Implement, workflow.RegisterOptions{Name: factoryworkflow.ImplementWorkflowName})
	env.RegisterWorkflowWithOptions(flows.Finish, workflow.RegisterOptions{Name: factoryworkflow.FinishWorkflowName})
	env.RegisterWorkflowWithOptions(flows.Withdraw, workflow.RegisterOptions{Name: factoryworkflow.WithdrawWorkflowName})
	env.RegisterWorkflowWithOptions(flows.NotPlanned, workflow.RegisterOptions{Name: factoryworkflow.NotPlannedWorkflowName})
	env.RegisterActivity(&activity.Activities{
		Paracell:          fakes.paracell,
		TicketTracker:     fakes.tracker,
		CodeReview:        fakes.codeReview,
		Agent:             fakes.agent,
		HeartbeatInterval: 10 * time.Millisecond,
	})
	return env
}

func requireCompleted(t *testing.T, env *testsuite.TestWorkflowEnvironment) {
	t.Helper()
	if !env.IsWorkflowCompleted() {
		t.Fatal("workflow did not complete")
	}
	if err := env.GetWorkflowError(); err != nil {
		t.Fatalf("workflow failed: %v", err)
	}
}

func requireFailed(t *testing.T, env *testsuite.TestWorkflowEnvironment) error {
	t.Helper()
	if !env.IsWorkflowCompleted() {
		t.Fatal("workflow did not complete")
	}
	err := env.GetWorkflowError()
	if err == nil {
		t.Fatal("workflow succeeded, want an error")
	}
	return err
}

const testRepository = "o/app"

// ref returns the ticket whose ID and issue number are both id, on the
// repository testRepository.
func ref(id string) port.TicketRef {
	number, err := strconv.Atoi(id)
	if err != nil {
		panic(err)
	}
	return port.TicketRef{ID: id, Repository: testRepository, Number: number}
}

func refs(ids ...string) []port.TicketRef {
	tickets := make([]port.TicketRef, 0, len(ids))
	for _, id := range ids {
		tickets = append(tickets, ref(id))
	}
	return tickets
}
