package eventlog

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.temporal.io/sdk/log"
)

const (
	eventsDir       = "events"
	implementPrefix = "implement-"
	logSuffix       = ".jsonl"
	ticketKey       = "ticket"
	workflowKey     = "workflow"
)

// temporalKeys renames the keys the Temporal loggers add to the keys of the
// event log. When a key comes twice in a line, the first one is kept.
var temporalKeys = map[string]string{
	"WorkflowID":   workflowKey,
	"RunID":        "run",
	"WorkflowType": "workflowType",
	"ActivityType": "activity",
	"Attempt":      "attempt",
}

func Dir(root string) string {
	return filepath.Join(root, ".paracell-factory", "logs")
}

type Store struct {
	dir     string
	session func(ticketID string) string
	now     func() time.Time
	mu      sync.Mutex
}

func NewStore(root string, session func(ticketID string) string) *Store {
	return &Store{dir: Dir(root), session: session, now: time.Now}
}

func (s *Store) ticketDir(ticketID string) (string, error) {
	if ticketID == "" || ticketID == "." || ticketID == ".." || strings.ContainsAny(ticketID, `/\`) {
		return "", fmt.Errorf("ticket ID %q cannot name a log directory", ticketID)
	}
	return filepath.Join(s.dir, "tickets", ticketID), nil
}

// ImplementLog opens the log of one attempt of the implementation agent. It
// is the only file in the ticket's log directory.
func (s *Store) ImplementLog(ticketID string, attempt int32) (io.WriteCloser, error) {
	dir, err := s.ticketDir(ticketID)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create the log directory of ticket %s: %w", ticketID, err)
	}
	file, err := os.OpenFile(filepath.Join(dir, implementLogName(attempt)), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open the agent log of ticket %s: %w", ticketID, err)
	}
	return file, nil
}

func implementLogName(attempt int32) string {
	return implementPrefix + strconv.Itoa(int(attempt)) + logSuffix
}

func (s *Store) record(event map[string]any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ticketID, ok := event[ticketKey].(string); ok && ticketID != "" && s.session != nil {
		event["session"] = s.session(ticketID)
	}
	line, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("encode the event %v: %w", event["event"], err)
	}
	return appendLine(filepath.Join(s.dir, eventsDir, s.now().Format("20060102")+logSuffix), append(line, '\n'))
}

func appendLine(path string, line []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create the log directory %s: %w", filepath.Dir(path), err)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open the event log %s: %w", path, err)
	}
	if _, err := file.Write(line); err != nil {
		file.Close()
		return fmt.Errorf("write the event log %s: %w", path, err)
	}
	return file.Close()
}

// TicketLogs holds the lines of the event logs that name a ticket, oldest
// first, and the paths of the logs of its implementation agent, by attempt.
type TicketLogs struct {
	Events    []string
	AgentLogs []string
}

func (s *Store) TicketLogs(ticketID string) (TicketLogs, error) {
	dir, err := s.ticketDir(ticketID)
	if err != nil {
		return TicketLogs{}, err
	}
	events, err := s.ticketEvents(ticketID)
	if err != nil {
		return TicketLogs{}, err
	}
	agentLogs, err := implementLogs(dir)
	if err != nil {
		return TicketLogs{}, fmt.Errorf("read the agent logs of ticket %s: %w", ticketID, err)
	}
	if len(events) == 0 && len(agentLogs) == 0 {
		return TicketLogs{}, fmt.Errorf("no logs of ticket %s in %s", ticketID, s.dir)
	}
	return TicketLogs{Events: events, AgentLogs: agentLogs}, nil
}

// ticketEvents reads the daily event logs in order and keeps the lines whose
// ticket is ticketID.
func (s *Store) ticketEvents(ticketID string) ([]string, error) {
	paths, err := filepath.Glob(filepath.Join(s.dir, eventsDir, "*"+logSuffix))
	if err != nil {
		return nil, fmt.Errorf("list the event logs: %w", err)
	}
	slices.Sort(paths)
	var events []string
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read the event log %s: %w", path, err)
		}
		for line := range strings.Lines(string(content)) {
			var event struct {
				Ticket string `json:"ticket"`
			}
			if json.Unmarshal([]byte(line), &event) == nil && event.Ticket == ticketID {
				events = append(events, strings.TrimSuffix(line, "\n"))
			}
		}
	}
	return events, nil
}

func implementLogs(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	attempts := map[string]int{}
	var paths []string
	for _, entry := range entries {
		number, found := strings.CutPrefix(strings.TrimSuffix(entry.Name(), logSuffix), implementPrefix)
		attempt, err := strconv.Atoi(number)
		if entry.IsDir() || !found || !strings.HasSuffix(entry.Name(), logSuffix) || err != nil {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		attempts[path] = attempt
		paths = append(paths, path)
	}
	slices.SortFunc(paths, func(a, b string) int { return attempts[a] - attempts[b] })
	return paths, nil
}

type Logger struct {
	store *Store
	next  log.Logger
}

var _ log.Logger = Logger{}

func NewLogger(store *Store, next log.Logger) Logger {
	return Logger{store: store, next: next}
}

func (l Logger) Debug(msg string, keyvals ...any) {
	l.next.Debug(msg, keyvals...)
}

func (l Logger) Info(msg string, keyvals ...any) {
	l.next.Info(msg, keyvals...)
	l.record("INFO", msg, keyvals)
}

func (l Logger) Warn(msg string, keyvals ...any) {
	l.next.Warn(msg, keyvals...)
	l.record("WARN", msg, keyvals)
}

func (l Logger) Error(msg string, keyvals ...any) {
	l.next.Error(msg, keyvals...)
	l.record("ERROR", msg, keyvals)
}

func (l Logger) record(level string, msg string, keyvals []any) {
	event, found := eventOf(level, msg, keyvals)
	if !found {
		return
	}
	event["time"] = l.store.now().Format(time.RFC3339Nano)
	if err := l.store.record(event); err != nil {
		l.next.Error("could not write the event log", "error", err)
	}
}

func eventOf(level string, msg string, keyvals []any) (map[string]any, bool) {
	event := map[string]any{"level": level, "event": msg}
	for i := 0; i < len(keyvals); i += 2 {
		key := fmt.Sprint(keyvals[i])
		var value any
		if i+1 < len(keyvals) {
			value = keyvals[i+1]
		}
		if renamed, found := temporalKeys[key]; found {
			key = renamed
		}
		if _, set := event[key]; set {
			continue
		}
		event[key] = jsonValue(value)
	}
	if workflowID, ok := event[workflowKey].(string); !ok || workflowID == "" {
		return nil, false
	}
	if _, ok := event["result"]; !ok {
		event["result"] = strings.ToLower(level)
	}
	return event, true
}

func jsonValue(value any) any {
	switch v := value.(type) {
	case nil, string, bool, int, int32, int64, uint, uint32, uint64, float32, float64:
		return v
	case error:
		return v.Error()
	default:
		if encoded, err := json.Marshal(v); err == nil {
			return json.RawMessage(encoded)
		}
		return fmt.Sprint(v)
	}
}
