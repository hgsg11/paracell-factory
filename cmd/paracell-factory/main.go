package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	factory "github.com/hgsg11/paracell-factory/internal"
	"github.com/hgsg11/paracell-factory/internal/adapter/claude"
	"github.com/hgsg11/paracell-factory/internal/adapter/command"
	"github.com/hgsg11/paracell-factory/internal/adapter/eventlog"
	"github.com/hgsg11/paracell-factory/internal/adapter/githubpr"
	"github.com/hgsg11/paracell-factory/internal/adapter/githubproject"
	"github.com/hgsg11/paracell-factory/internal/adapter/githubsetup"
	"github.com/hgsg11/paracell-factory/internal/adapter/paracellcli"
	factoryconfig "github.com/hgsg11/paracell-factory/internal/config"
	"github.com/hgsg11/paracell-factory/internal/domain/port"
	"github.com/hgsg11/paracell-factory/internal/setup"
	"github.com/hgsg11/paracell-factory/internal/workflow"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/log"
)

const (
	usage            = "usage: paracell-factory [--address <host:port>] [--namespace <namespace>] [--task-queue <task-queue>]\n       paracell-factory init --repo <owner/name> [--owner <login>] [--title <title>] [--template <owner>/<number>]\n       paracell-factory log <ticket-id>"
	logUsage         = "usage: paracell-factory log <ticket-id>"
	initUsage        = "usage: paracell-factory init --repo <owner/name> [--owner <login>] [--title <title>] [--template <owner>/<number>]"
	logCommand       = "log"
	initCommand      = "init"
	defaultAddress   = "localhost:7233"
	defaultNamespace = "default"
	defaultTaskQueue = "paracell-factory"
	envAddress       = "TEMPORAL_ADDRESS"
	envNamespace     = "TEMPORAL_NAMESPACE"
	envTaskQueue     = "PARACELL_FACTORY_TASK_QUEUE"
	envRoot          = "PARACELL_ROOT"
	paracellFileName = "paracell.yaml"
)

type Connection struct {
	Address   string
	Namespace string
	TaskQueue string
}

func main() {
	root, err := resolveRoot(os.Getenv, os.Getwd)
	if err == nil {
		err = run(context.Background(), os.Args[1:], root)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func parseConnection(args []string) (Connection, error) {
	if len(args)%2 != 0 {
		return Connection{}, errors.New(usage)
	}
	var flags Connection
	seen := map[string]bool{}
	for i := 0; i < len(args); i += 2 {
		option, value := args[i], args[i+1]
		if seen[option] || value == "" {
			return Connection{}, errors.New(usage)
		}
		seen[option] = true
		switch option {
		case "--address":
			flags.Address = value
		case "--namespace":
			flags.Namespace = value
		case "--task-queue":
			flags.TaskQueue = value
		default:
			return Connection{}, errors.New(usage)
		}
	}
	return flags, nil
}

func resolveConnection(flags Connection, getenv func(string) string) Connection {
	return Connection{
		Address:   firstNonEmpty(flags.Address, getenv(envAddress), defaultAddress),
		Namespace: firstNonEmpty(flags.Namespace, getenv(envNamespace), defaultNamespace),
		TaskQueue: firstNonEmpty(flags.TaskQueue, getenv(envTaskQueue), defaultTaskQueue),
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func resolveRoot(getenv func(string) string, getwd func() (string, error)) (string, error) {
	if root := getenv(envRoot); root != "" {
		return root, nil
	}
	root, err := getwd()
	if err != nil {
		return "", fmt.Errorf("resolve the paracell workspace: %w", err)
	}
	return root, nil
}

func requireWorkspace(root string) error {
	for _, name := range []string{paracellFileName, factoryconfig.FileName} {
		path := filepath.Join(root, name)
		_, err := os.Stat(path)
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("start paracell-factory in a paracell workspace, the directory that holds %s and %s: %s is missing", paracellFileName, factoryconfig.FileName, path)
		}
		if err != nil {
			return fmt.Errorf("check the paracell workspace %s: %w", root, err)
		}
	}
	return nil
}

func newLogStore(root string) *eventlog.Store {
	return eventlog.NewStore(root, func(ticketID string) string { return claude.SessionID(port.TicketRef{ID: ticketID}) })
}

func runLog(stdout io.Writer, args []string, root string) error {
	if len(args) != 1 || args[0] == "" {
		return errors.New(logUsage)
	}
	logs, err := newLogStore(root).TicketLogs(args[0])
	if err != nil {
		return err
	}
	for _, event := range logs.Events {
		fmt.Fprintln(stdout, event)
	}
	fmt.Fprintln(stdout, "\nimplementation agent logs:")
	if len(logs.AgentLogs) == 0 {
		fmt.Fprintln(stdout, "(none)")
	}
	for _, path := range logs.AgentLogs {
		fmt.Fprintln(stdout, path)
	}
	return nil
}

func parseInit(args []string, root string) (setup.Request, error) {
	if len(args)%2 != 0 {
		return setup.Request{}, errors.New(initUsage)
	}
	values := map[string]string{}
	for i := 0; i < len(args); i += 2 {
		option, value := args[i], args[i+1]
		if _, seen := values[option]; seen || value == "" {
			return setup.Request{}, errors.New(initUsage)
		}
		switch option {
		case "--repo", "--owner", "--title", "--template":
			values[option] = value
		default:
			return setup.Request{}, errors.New(initUsage)
		}
	}
	if values["--repo"] == "" {
		return setup.Request{}, errors.New(initUsage)
	}
	template := setup.DefaultTemplate()
	if value, given := values["--template"]; given {
		parsed, err := setup.ParseTemplate(value)
		if err != nil {
			return setup.Request{}, err
		}
		template = parsed
	}
	return setup.NewRequest(root, values["--repo"], values["--owner"], values["--title"], template)
}

func runInit(ctx context.Context, stdout io.Writer, board setup.Board, args []string, root string) error {
	request, err := parseInit(args, root)
	if err != nil {
		return err
	}
	result, err := setup.InitWorkspaceUseCase{Board: board}.Execute(ctx, request)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "project: %s\nconfig: %s\n\nnext:\n", result.ProjectURL, result.ConfigPath)
	fmt.Fprintln(stdout, "  1. set implement.permissionMode, allowedTools, and disallowedTools in paracell-factory.yaml so that the implementation agent can work")
	fmt.Fprintln(stdout, "  2. turn off the project's built-in workflow \"Item closed\" in the project's Workflows settings: while it is on, it moves the card of a merged pull request's issue to Done before finish can find it in review, and the ticket is never finished")
	fmt.Fprintln(stdout, "  3. start Temporal and run paracell-factory in this workspace")
	return nil
}

func run(ctx context.Context, args []string, root string) error {
	if len(args) > 0 && args[0] == logCommand {
		return runLog(os.Stdout, args[1:], root)
	}
	if len(args) > 0 && args[0] == initCommand {
		return runInit(ctx, os.Stdout, githubsetup.Adapter{Runner: command.ExecRunner{}}, args[1:], root)
	}
	flags, err := parseConnection(args)
	if err != nil {
		return err
	}
	if err := requireWorkspace(root); err != nil {
		return err
	}
	cfg, err := factoryconfig.Load(filepath.Join(root, factoryconfig.FileName))
	if err != nil {
		return err
	}
	connection := resolveConnection(flags, os.Getenv)
	logStore := newLogStore(root)
	logger := eventlog.NewLogger(logStore, log.NewStructuredLogger(slog.New(slog.NewTextHandler(os.Stderr, nil))))
	temporalClient, err := client.Dial(client.Options{HostPort: connection.Address, Namespace: connection.Namespace, Logger: logger})
	if err != nil {
		return fmt.Errorf("connect to Temporal at %s: %w", connection.Address, err)
	}
	defer temporalClient.Close()
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	execRunner := command.ExecRunner{}
	factoryWorker, err := factory.NewWorker(ctx, temporalClient, factory.Options{
		TaskQueue: connection.TaskQueue,
		Settings: workflow.Settings{
			MaxImplementing:        cfg.Dispatch.MaxImplementing,
			Model:                  cfg.Implement.Model,
			NotPlannedPollInterval: factoryconfig.NotPlannedPollInterval,
		},
	}, factory.Ports{
		Paracell: paracellcli.Adapter{Runner: execRunner, Root: root},
		TicketTracker: githubproject.Adapter{
			Runner:        execRunner,
			Owner:         cfg.Tickets.Project.Owner,
			ProjectNumber: cfg.Tickets.Project.Number,
			StatusField:   cfg.Tickets.StatusField,
			Columns:       cfg.Tickets.Columns,
			FailureLabel:  cfg.Tickets.FailureLabel,
		},
		CodeReview: githubpr.Adapter{Runner: execRunner},
		Agent:      claude.Adapter{Runner: execRunner, Root: root, Logs: logStore, Permissions: cfg.Implement.Permissions},
	})
	if err != nil {
		return err
	}
	interrupt := make(chan any)
	go func() {
		<-ctx.Done()
		close(interrupt)
	}()
	return factoryWorker.Run(interrupt)
}
