package factory

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	factoryworkflow "github.com/hgsg11/paracell-factory/internal/workflow"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
)

type stubSchedules struct {
	client.ScheduleClient
	err     error
	created []string
}

func (s *stubSchedules) Create(_ context.Context, options client.ScheduleOptions) (client.ScheduleHandle, error) {
	s.created = append(s.created, options.ID)
	return nil, s.err
}

func TestScheduleOptions_AC3_各ワークフローを決まった間隔で前の回が動いていれば飛ばして起動する(t *testing.T) {
	got := scheduleOptions("q")

	want := []struct {
		id         string
		every      time.Duration
		workflowID string
		workflow   string
	}{
		{EnqueueScheduleID, 5 * time.Minute, factoryworkflow.EnqueueWorkflowID, factoryworkflow.EnqueueWorkflowName},
		{DispatchScheduleID, 30 * time.Second, factoryworkflow.DispatchWorkflowID, factoryworkflow.DispatchWorkflowName},
		{FinishScheduleID, time.Minute, factoryworkflow.FinishWorkflowID, factoryworkflow.FinishWorkflowName},
		{WithdrawScheduleID, time.Minute, factoryworkflow.WithdrawWorkflowID, factoryworkflow.WithdrawWorkflowName},
		{NotPlannedScheduleID, time.Minute, factoryworkflow.NotPlannedWorkflowID, factoryworkflow.NotPlannedWorkflowName},
	}
	if len(got) != len(want) {
		t.Fatalf("schedules = %+v", got)
	}
	for i, w := range want {
		options := got[i]
		action, ok := options.Action.(*client.ScheduleWorkflowAction)
		if !ok || options.ID != w.id || len(options.Spec.Intervals) != 1 || options.Spec.Intervals[0].Every != w.every ||
			options.Overlap != enumspb.SCHEDULE_OVERLAP_POLICY_SKIP || action.ID != w.workflowID || action.Workflow != w.workflow || action.TaskQueue != "q" {
			t.Errorf("schedule %d = %+v, action = %+v; want %+v", i, options, options.Action, w)
		}
	}
}

func TestEnsureSchedules_AC3_既にあるScheduleは成功として扱う(t *testing.T) {
	schedules := &stubSchedules{err: temporal.ErrScheduleAlreadyRunning}

	err := ensureSchedules(context.Background(), schedules, "q")

	want := []string{EnqueueScheduleID, DispatchScheduleID, FinishScheduleID, WithdrawScheduleID, NotPlannedScheduleID}
	if err != nil || !slices.Equal(schedules.created, want) {
		t.Fatalf("err = %v, created = %v; want every schedule tried without an error", err, schedules.created)
	}
}

func TestEnsureSchedules_AC3_ほかのエラーはScheduleIDを添えて返す(t *testing.T) {
	failure := errors.New("permission denied")
	schedules := &stubSchedules{err: failure}

	err := ensureSchedules(context.Background(), schedules, "q")

	if !errors.Is(err, failure) || len(schedules.created) != 1 {
		t.Fatalf("err = %v, created = %v; want the error after the first schedule", err, schedules.created)
	}
}
