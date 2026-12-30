package eventlog

import (
	"encoding/json"
	"errors"
	"io"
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

func TestLogger_AC1_workflowのイベントを日ごとの全体のログに1行1件のJSONで書く(t *testing.T) {
	store, root := newTestStore(t)
	next := &recordingNext{}
	logger := NewLogger(store, next)

	logger.Info("dispatch", "result", "no queued tickets", "WorkflowID", "dispatch", "RunID", "r1", "queued", 0)
	logger.Warn("enqueue", "WorkflowID", "enqueue")

	lines := readLines(t, filepath.Join(root, ".paracell-factory", "logs", "events", "20261230.jsonl"))
	if len(lines) != 2 {
		t.Fatalf("lines = %q, want 2", lines)
	}
	first, second := decode(t, lines[0]), decode(t, lines[1])
	if first["event"] != "dispatch" || first["result"] != "no queued tickets" || first["workflow"] != "dispatch" || first["run"] != "r1" || first["time"] == nil || first["queued"] != 0.0 {
		t.Fatalf("first event = %v", first)
	}
	if second["result"] != "warn" {
		t.Fatalf("second event = %v, want the level as the result when none is given", second)
	}
	if !slices.Equal(next.lines, []string{"INFO dispatch", "WARN enqueue"}) {
		t.Fatalf("next logger got %q, want every line", next.lines)
	}
}

func TestLogger_AC2_チケットのイベントはチケットのログにも同じ行を書きセッションIDを付ける(t *testing.T) {
	store, root := newTestStore(t)
	logger := NewLogger(store, &recordingNext{})

	logger.Info("ticket started", "result", "started", "workflow", "dispatch", "ticket", "7001", "issue", "o/app#1")
	logger.Error("implement failed", "result", "no pull request", "workflow", "implement-7002", "ticket", "7002", "issue", "o/app#2", "error", errors.New("no pull request"))
	logger.Info("dispatch", "result", "queued tickets", "workflow", "dispatch")

	logs := filepath.Join(root, ".paracell-factory", "logs")
	all := readLines(t, filepath.Join(logs, "events", "20261230.jsonl"))
	ticket := readLines(t, filepath.Join(logs, "tickets", "7002", "events.jsonl"))
	if len(all) != 3 || !slices.Equal(ticket, []string{all[1]}) {
		t.Fatalf("all = %q, ticket 7002 = %q; want the ticket lines to match the whole log", all, ticket)
	}
	event := decode(t, ticket[0])
	if event["session"] != "session-7002" || event["error"] != "no pull request" || event["issue"] != "o/app#2" || event["workflow"] != "implement-7002" {
		t.Fatalf("ticket event = %v", event)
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

func TestStore_AC3_agentのログをチケットのディレクトリに試行ごとに追記で書く(t *testing.T) {
	store, root := newTestStore(t)
	for _, write := range []struct {
		open    func() (io.WriteCloser, error)
		content string
	}{
		{func() (io.WriteCloser, error) { return store.QueueLog("7003") }, "queue\n"},
		{func() (io.WriteCloser, error) { return store.ImplementLog("7003", 1) }, "first\n"},
		{func() (io.WriteCloser, error) { return store.ImplementLog("7003", 1) }, "again\n"},
		{func() (io.WriteCloser, error) { return store.ImplementLog("7003", 2) }, "second\n"},
	} {
		file, err := write.open()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(write.content)); err != nil {
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}

	dir := filepath.Join(root, ".paracell-factory", "logs", "tickets", "7003")
	if lines := readLines(t, filepath.Join(dir, "implement-1.jsonl")); !slices.Equal(lines, []string{"first", "again"}) {
		t.Fatalf("implement-1 = %q", lines)
	}
	logs, err := store.TicketLogs("7003")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(dir, "queue.jsonl"), filepath.Join(dir, "implement-1.jsonl"), filepath.Join(dir, "implement-2.jsonl")}
	if !slices.Equal(logs.AgentLogs, want) || logs.Events != "" {
		t.Fatalf("ticket logs = %+v, want %q and no events", logs, want)
	}
}

func TestStore_AC6_TicketLogsはチケットのイベントを返しログがなければエラーにする(t *testing.T) {
	store, _ := newTestStore(t)
	NewLogger(store, &recordingNext{}).Info("ticket queued", "result", "marked", "workflow", "enqueue", "ticket", "7004")

	logs, err := store.TicketLogs("7004")
	if err != nil || !strings.Contains(logs.Events, `"event":"ticket queued"`) || len(logs.AgentLogs) != 0 {
		t.Fatalf("TicketLogs = %+v, %v; want the event", logs, err)
	}
	if _, err := store.TicketLogs("7005"); err == nil || !strings.Contains(err.Error(), "no logs of ticket 7005") {
		t.Fatalf("TicketLogs of an unknown ticket = %v, want an error", err)
	}
}

func TestStore_AC3_ディレクトリを名指せないチケットIDを拒む(t *testing.T) {
	store, _ := newTestStore(t)
	for _, id := range []string{"", ".", "..", "../x", `a\b`} {
		if _, err := store.QueueLog(id); err == nil {
			t.Errorf("QueueLog(%q) succeeded, want an error", id)
		}
		if _, err := store.TicketLogs(id); err == nil {
			t.Errorf("TicketLogs(%q) succeeded, want an error", id)
		}
	}
}
