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
	ticketEventsFile = "events.jsonl"
	queueLogFile     = "queue.jsonl"
	implementPrefix  = "implement-"
	logSuffix        = ".jsonl"
	ticketKey        = "ticket"
	workflowKey      = "workflow"
	temporalWorkflow = "WorkflowID"
	temporalRun      = "RunID"
)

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

func (s *Store) QueueLog(ticketID string) (io.WriteCloser, error) {
	return s.openAgentLog(ticketID, queueLogFile)
}

func (s *Store) ImplementLog(ticketID string, attempt int32) (io.WriteCloser, error) {
	return s.openAgentLog(ticketID, implementPrefix+strconv.Itoa(int(attempt))+logSuffix)
}

func (s *Store) openAgentLog(ticketID string, name string) (io.WriteCloser, error) {
	dir, err := s.ticketDir(ticketID)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create the log directory of ticket %s: %w", ticketID, err)
	}
	file, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open the agent log of ticket %s: %w", ticketID, err)
	}
	return file, nil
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
	line = append(line, '\n')
	paths := []string{filepath.Join(s.dir, "events", s.now().Format("20060102")+logSuffix)}
	if ticketID, ok := event[ticketKey].(string); ok && ticketID != "" {
		dir, err := s.ticketDir(ticketID)
		if err != nil {
			return err
		}
		paths = append(paths, filepath.Join(dir, ticketEventsFile))
	}
	var failures []error
	for _, path := range paths {
		failures = append(failures, appendLine(path, line))
	}
	return errors.Join(failures...)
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

type TicketLogs struct {
	Events    string
	AgentLogs []string
}

func (s *Store) TicketLogs(ticketID string) (TicketLogs, error) {
	dir, err := s.ticketDir(ticketID)
	if err != nil {
		return TicketLogs{}, err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return TicketLogs{}, fmt.Errorf("no logs of ticket %s in %s", ticketID, dir)
	}
	if err != nil {
		return TicketLogs{}, fmt.Errorf("read the logs of ticket %s: %w", ticketID, err)
	}
	var logs TicketLogs
	for _, entry := range entries {
		if entry.IsDir() || entry.Name() == ticketEventsFile || !strings.HasSuffix(entry.Name(), logSuffix) {
			continue
		}
		logs.AgentLogs = append(logs.AgentLogs, filepath.Join(dir, entry.Name()))
	}
	slices.SortFunc(logs.AgentLogs, func(a, b string) int { return agentLogOrder(a) - agentLogOrder(b) })
	events, err := os.ReadFile(filepath.Join(dir, ticketEventsFile))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return TicketLogs{}, fmt.Errorf("read the events of ticket %s: %w", ticketID, err)
	}
	logs.Events = string(events)
	return logs, nil
}

func agentLogOrder(path string) int {
	name := filepath.Base(path)
	if name == queueLogFile {
		return 0
	}
	attempt, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, implementPrefix), logSuffix))
	if err != nil {
		return 1 << 30
	}
	return attempt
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
		switch key {
		case temporalWorkflow:
			key = workflowKey
		case temporalRun:
			key = "run"
		}
		if _, set := event[key]; set && key == workflowKey {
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
		return fmt.Sprint(v)
	}
}
