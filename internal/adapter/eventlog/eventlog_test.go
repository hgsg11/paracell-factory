package eventlog

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type recordingNext struct {
	lines []string
}

func (n *recordingNext) Debug(msg string, _ ...any) { n.lines = append(n.lines, "DEBUG "+msg) }
func (n *recordingNext) Info(msg string, _ ...any)  { n.lines = append(n.lines, "INFO "+msg) }
func (n *recordingNext) Warn(msg string, _ ...any)  { n.lines = append(n.lines, "WARN "+msg) }
func (n *recordingNext) Error(msg string, _ ...any) { n.lines = append(n.lines, "ERROR "+msg) }

func newTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	root := t.TempDir()
	store := NewStore(root, func(ticketID string) string { return "session-" + ticketID })
	store.now = func() time.Time { return time.Date(2026, 12, 30, 9, 0, 0, 0, time.Local) }
	return store, root
}

func readLines(t *testing.T, path string) []string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(content), "\n"), "\n")
}

func decode(t *testing.T, line string) map[string]any {
	t.Helper()
	var event map[string]any
	if err := json.Unmarshal([]byte(line), &event); err != nil {
		t.Fatalf("line %q is not JSON: %v", line, err)
	}
	return event
}

func writeImplementLog(t *testing.T, store *Store, ticketID string, attempt int32, content string) {
	t.Helper()
	file, err := store.ImplementLog(ticketID, attempt)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestLogger_AC1_workflowのイベントを日ごとの全体のログに1行1件のJSONで書く(t *testing.T) {
	store, root := newTestStore(t)
	next := &recordingNext{}
	logger := NewLogger(store, next)

	logger.Info("workflow started", "WorkflowType", "dispatch", "WorkflowID", "dispatch", "RunID", "r1", "result", "started", "workflow", "dispatch")
	logger.Warn("enqueue", "WorkflowID", "enqueue")

	lines := readLines(t, filepath.Join(root, ".paracell-factory", "logs", "events", "20261230.jsonl"))
	if len(lines) != 2 {
		t.Fatalf("lines = %q, want 2", lines)
	}
	first, second := decode(t, lines[0]), decode(t, lines[1])
	if first["event"] != "workflow started" || first["result"] != "started" || first["workflow"] != "dispatch" || first["workflowType"] != "dispatch" || first["run"] != "r1" || first["time"] == nil {
		t.Fatalf("first event = %v", first)
	}
	if second["result"] != "warn" {
		t.Fatalf("second event = %v, want the level as the result when none is given", second)
	}
	if !slices.Equal(next.lines, []string{"INFO workflow started", "WARN enqueue"}) {
		t.Fatalf("next logger got %q, want every line", next.lines)
	}
}

func TestLogger_AC3_activityの行は名前と試行回数とチケットと結果をJSONで書きセッションIDを付ける(t *testing.T) {
	store, root := newTestStore(t)
	logger := NewLogger(store, &recordingNext{})
	type lookup struct {
		Repository string
		Number     int
		Found      bool
	}

	logger.Info("activity", "ActivityType", "FindPullRequest", "Attempt", int32(1), "WorkflowID", "implement-7001",
		"result", "completed", "workflow", "implement-7001", "activity", "FindPullRequest", "attempt", int32(1),
		"ticket", "7001", "issue", "o/app#1", "output", lookup{Repository: "o/app", Number: 80, Found: true})
	logger.Error("activity", "result", "failed", "error", errors.New("board unavailable"), "workflow", "enqueue", "activity", "MarkQueued", "attempt", int32(2), "ticket", "7002", "issue", "o/app#2")

	logs := filepath.Join(root, ".paracell-factory", "logs")
	lines := readLines(t, filepath.Join(logs, "events", "20261230.jsonl"))
	if len(lines) != 2 {
		t.Fatalf("lines = %q, want 2", lines)
	}
	found, failed := decode(t, lines[0]), decode(t, lines[1])
	output, _ := found["output"].(map[string]any)
	if found["activity"] != "FindPullRequest" || found["attempt"] != 1.0 || found["session"] != "session-7001" || found["issue"] != "o/app#1" || output["Number"] != 80.0 || output["Found"] != true {
		t.Fatalf("completed activity = %v", found)
	}
	if failed["result"] != "failed" || failed["error"] != "board unavailable" || failed["attempt"] != 2.0 || failed["ticket"] != "7002" {
		t.Fatalf("failed activity = %v", failed)
	}
	if _, err := os.Stat(filepath.Join(logs, "tickets")); !os.IsNotExist(err) {
		t.Fatalf("tickets directory exists (stat error: %v), want the events only in the whole log", err)
	}
}

func TestLogger_AC1_workflow_IDのない行とdebugの行はファイルに書かない(t *testing.T) {
	store, root := newTestStore(t)
	next := &recordingNext{}
	logger := NewLogger(store, next)

	logger.Info("Started Worker", "TaskQueue", "q")
	logger.Debug("ExecuteActivity", "WorkflowID", "dispatch")

	if _, err := os.Stat(filepath.Join(root, ".paracell-factory")); !os.IsNotExist(err) {
		t.Fatalf("log directory exists (stat error: %v), want nothing written", err)
	}
	if len(next.lines) != 2 {
		t.Fatalf("next logger got %q, want both lines", next.lines)
	}
}

func TestStore_AC4_チケットのディレクトリには実装のagentのログだけを試行ごとに追記で書く(t *testing.T) {
	store, root := newTestStore(t)
	writeImplementLog(t, store, "7003", 1, "first\n")
	writeImplementLog(t, store, "7003", 1, "again\n")
	writeImplementLog(t, store, "7003", 2, "second\n")
	writeImplementLog(t, store, "7003", 10, "tenth\n")
	NewLogger(store, &recordingNext{}).Info("activity", "result", "completed", "workflow", "enqueue", "activity", "QueueTicket", "ticket", "7003")

	dir := filepath.Join(root, ".paracell-factory", "logs", "tickets", "7003")
	if lines := readLines(t, filepath.Join(dir, "implement-1.jsonl")); !slices.Equal(lines, []string{"first", "again"}) {
		t.Fatalf("implement-1 = %q", lines)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if want := []string{"implement-1.jsonl", "implement-10.jsonl", "implement-2.jsonl"}; !slices.Equal(names, want) {
		t.Fatalf("ticket directory holds %q, want %q", names, want)
	}
	logs, err := store.TicketLogs("7003")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(dir, "implement-1.jsonl"), filepath.Join(dir, "implement-2.jsonl"), filepath.Join(dir, "implement-10.jsonl")}
	if !slices.Equal(logs.AgentLogs, want) {
		t.Fatalf("agent logs = %q, want %q", logs.AgentLogs, want)
	}
}

func TestStore_AC5_TicketLogsは日ごとのログからそのチケットの行を順に取り出しログがなければエラーにする(t *testing.T) {
	store, root := newTestStore(t)
	logger := NewLogger(store, &recordingNext{})
	logger.Info("activity", "result", "completed", "workflow", "enqueue", "activity", "QueueTicket", "ticket", "7004")
	store.now = func() time.Time { return time.Date(2026, 12, 31, 9, 0, 0, 0, time.Local) }
	logger.Info("activity", "result", "completed", "workflow", "dispatch", "activity", "StartTicket", "ticket", "7005")
	logger.Info("activity", "result", "completed", "workflow", "dispatch", "activity", "MarkImplementing", "ticket", "7004")
	logger.Info("workflow finished", "result", "completed", "workflow", "dispatch")
	events := filepath.Join(root, ".paracell-factory", "logs", "events")
	if err := os.WriteFile(filepath.Join(events, "notes.txt"), []byte(`{"ticket":"7004"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	logs, err := store.TicketLogs("7004")

	if err != nil || len(logs.Events) != 2 || len(logs.AgentLogs) != 0 {
		t.Fatalf("TicketLogs = %+v, %v; want the two lines of ticket 7004", logs, err)
	}
	if first, second := decode(t, logs.Events[0]), decode(t, logs.Events[1]); first["activity"] != "QueueTicket" || second["activity"] != "MarkImplementing" {
		t.Fatalf("events = %q, want them oldest first", logs.Events)
	}
	if _, err := store.TicketLogs("7009"); err == nil || !strings.Contains(err.Error(), "no logs of ticket 7009") {
		t.Fatalf("TicketLogs of an unknown ticket = %v, want an error", err)
	}
}

func TestStore_AC4_ディレクトリを名指せないチケットIDを拒む(t *testing.T) {
	store, _ := newTestStore(t)
	for _, id := range []string{"", ".", "..", "../x", `a\b`} {
		if _, err := store.ImplementLog(id, 1); err == nil {
			t.Errorf("ImplementLog(%q) succeeded, want an error", id)
		}
		if _, err := store.TicketLogs(id); err == nil {
			t.Errorf("TicketLogs(%q) succeeded, want an error", id)
		}
	}
}
