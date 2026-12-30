package factory

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/hgsg11/paracell-factory/internal/domain/port"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
)

type loggedLine struct {
	level   string
	msg     string
	keyvals map[string]any
}

type recordingLogger struct {
	mu    sync.Mutex
	lines []loggedLine
}

func (l *recordingLogger) Debug(string, ...any)             {}
func (l *recordingLogger) Info(msg string, keyvals ...any)  { l.record("INFO", msg, keyvals) }
func (l *recordingLogger) Warn(msg string, keyvals ...any)  { l.record("WARN", msg, keyvals) }
func (l *recordingLogger) Error(msg string, keyvals ...any) { l.record("ERROR", msg, keyvals) }

func (l *recordingLogger) record(level string, msg string, keyvals []any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	values := map[string]any{}
	for i := 0; i+1 < len(keyvals); i += 2 {
		key := fmt.Sprint(keyvals[i])
		if _, set := values[key]; !set {
			values[key] = keyvals[i+1]
		}
	}
	l.lines = append(l.lines, loggedLine{level: level, msg: msg, keyvals: values})
}

func (l *recordingLogger) named(msg string) []loggedLine {
	l.mu.Lock()
	defer l.mu.Unlock()
	var named []loggedLine
	for _, line := range l.lines {
		if line.msg == msg {
			named = append(named, line)
		}
	}
	return named
}

var ticket7 = port.TicketRef{ID: "7007", Repository: "o/app", Number: 7}

type testActivities struct {
	failures int
}

func (a *testActivities) Lookup(_ context.Context, ticket port.TicketRef, _ string) (port.PullRequestLookup, error) {
	return port.PullRequestLookup{Repository: ticket.Repository, Number: 80, Found: true}, nil
}

func (a *testActivities) Flaky(ctx context.Context, _ port.QueueRequest) error {
	if activity.GetInfo(ctx).Attempt <= int32(a.failures) {
		return errors.New("board unavailable")
	}
	return nil
}

func (a *testActivities) Plain(context.Context) error {
	return nil
}

func testWorkflow(ctx workflow.Context, ticket port.TicketRef) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 2, InitialInterval: time.Millisecond},
	})
	var activities *testActivities
	if err := workflow.ExecuteActivity(ctx, activities.Plain).Get(ctx, nil); err != nil {
		return err
	}
	if err := workflow.ExecuteActivity(ctx, activities.Lookup, ticket, "message").Get(ctx, nil); err != nil {
		return err
	}
	return workflow.ExecuteActivity(ctx, activities.Flaky, port.QueueRequest{Ticket: ticket}).Get(ctx, nil)
}

func runIntercepted(t *testing.T, failures int) (*recordingLogger, error) {
	t.Helper()
	logger := &recordingLogger{}
	var suite testsuite.WorkflowTestSuite
	suite.SetLogger(logger)
	env := suite.NewTestWorkflowEnvironment()
	env.SetWorkerOptions(workerOptions())
	env.RegisterWorkflowWithOptions(testWorkflow, workflow.RegisterOptions{Name: "test"})
	env.RegisterActivity(&testActivities{failures: failures})

	env.ExecuteWorkflow("test", ticket7)

	if !env.IsWorkflowCompleted() {
		t.Fatal("workflow did not complete")
	}
	return logger, env.GetWorkflowError()
}

func TestInterceptor_AC2_workflowの開始と終了を1行ずつチケット付きで書く(t *testing.T) {
	logger, err := runIntercepted(t, 0)

	if err != nil {
		t.Fatal(err)
	}
	started, finished := logger.named(WorkflowStartedEvent), logger.named(WorkflowFinishedEvent)
	if len(started) != 1 || len(finished) != 1 {
		t.Fatalf("started = %+v, finished = %+v; want one line each", started, finished)
	}
	for _, line := range []loggedLine{started[0], finished[0]} {
		if line.keyvals["workflowType"] != "test" || line.keyvals["ticket"] != "7007" || line.keyvals["issue"] != "o/app#7" || line.keyvals["workflow"] == nil {
			t.Errorf("line = %+v, want the workflow type, ticket, and issue", line)
		}
	}
	if started[0].keyvals["result"] != "started" || finished[0].keyvals["result"] != "completed" {
		t.Fatalf("results = %v, %v", started[0].keyvals["result"], finished[0].keyvals["result"])
	}
}

func TestInterceptor_AC2_activityは試行のたびに名前と試行回数と結果かエラー文を書く(t *testing.T) {
	logger, err := runIntercepted(t, 1)

	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, line := range logger.named(ActivityEvent) {
		names = append(names, fmt.Sprintf("%s/%v/%v", line.keyvals["activity"], line.keyvals["attempt"], line.keyvals["result"]))
	}
	if want := []string{"Plain/1/completed", "Lookup/1/completed", "Flaky/1/failed", "Flaky/2/completed"}; !slices.Equal(names, want) {
		t.Fatalf("activity lines = %q, want %q", names, want)
	}
	lines := logger.named(ActivityEvent)
	if _, found := lines[0].keyvals["output"]; found || lines[0].keyvals["ticket"] != nil {
		t.Errorf("Plain line = %+v, want no output and no ticket", lines[0])
	}
	if output, ok := lines[1].keyvals["output"].(port.PullRequestLookup); !ok || output.Number != 80 || lines[1].keyvals["issue"] != "o/app#7" {
		t.Errorf("Lookup line = %+v, want its result and the issue", lines[1])
	}
	if failure, ok := lines[2].keyvals["error"].(error); !ok || lines[2].level != "ERROR" || failure.Error() != "board unavailable" || lines[2].keyvals["ticket"] != "7007" {
		t.Errorf("failed Flaky line = %+v, want the error and the ticket", lines[2])
	}
}

func TestInterceptor_AC2_workflowが失敗したら終了の行にエラーを書く(t *testing.T) {
	logger, err := runIntercepted(t, 2)

	if err == nil {
		t.Fatal("workflow succeeded, want an error")
	}
	finished := logger.named(WorkflowFinishedEvent)
	if len(finished) != 1 || finished[0].keyvals["result"] != "failed" || finished[0].keyvals["error"] == nil || finished[0].level != "ERROR" {
		t.Fatalf("finished = %+v, want one failed line with the error", finished)
	}
}

func TestTicketKeyvals_AC3_チケットを持つ引数からticketとissueを取る(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []any
		want []any
	}{
		{"TicketRef", []any{ticket7, "message"}, []any{"ticket", "7007", "issue", "o/app#7"}},
		{"QueueRequest", []any{port.QueueRequest{Ticket: ticket7}}, []any{"ticket", "7007", "issue", "o/app#7"}},
		{"ImplementRequest", []any{port.ImplementRequest{Ticket: ticket7}}, []any{"ticket", "7007", "issue", "o/app#7"}},
		{"なし", []any{"message"}, nil},
		{"引数なし", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ticketKeyvals(tc.args); !slices.Equal(got, tc.want) {
				t.Fatalf("ticketKeyvals = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestWorkerOptions_AC1_workerはログのinterceptorを通す(t *testing.T) {
	options := workerOptions()

	if len(options.Interceptors) != 1 {
		t.Fatalf("interceptors = %v, want the logging interceptor", options.Interceptors)
	}
	if _, ok := options.Interceptors[0].(*LoggingInterceptor); !ok {
		t.Fatalf("interceptor = %T, want LoggingInterceptor", options.Interceptors[0])
	}
}
