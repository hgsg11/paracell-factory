package paracellcli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hgsg11/paracell-factory/internal/adapter/command"
	"github.com/hgsg11/paracell-factory/internal/domain/port"
)

// ticket has an ID that differs from its issue number, so that a test sees
// which one reaches paracell.
var ticket = port.TicketRef{ID: "3007", Repository: "o/app", Number: 7}

type fakeRunner struct {
	err      error
	commands []command.Command
}

func (r *fakeRunner) Output(_ context.Context, cmd command.Command) (string, error) {
	r.commands = append(r.commands, cmd)
	return "", r.err
}

func TestAdapter_AC5_各メソッドはプロジェクトのルートでチケットのIDだけを渡してparacellコマンドを呼ぶ(t *testing.T) {
	cases := []struct {
		name string
		call func(Adapter) error
		args []string
	}{
		{"StartTicket", func(a Adapter) error { return a.StartTicket(context.Background(), ticket) }, []string{"start", "3007", "--headless"}},
		{"FinishTicket", func(a Adapter) error { return a.FinishTicket(context.Background(), ticket) }, []string{"done", "3007"}},
		{"AbandonTicket", func(a Adapter) error { return a.AbandonTicket(context.Background(), ticket) }, []string{"abandon", "3007"}},
		{"DropTicket", func(a Adapter) error { return a.DropTicket(context.Background(), ticket) }, []string{"dequeue", "3007"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runner := &fakeRunner{}
			adapter := Adapter{Runner: runner, Root: "/project"}

			err := tc.call(adapter)

			if err != nil {
				t.Fatalf("%s = %v, want success on exit code 0", tc.name, err)
			}
			if len(runner.commands) != 1 {
				t.Fatalf("commands = %+v, want one", runner.commands)
			}
			got := runner.commands[0]
			if got.Name != "paracell" || got.Dir != "/project" || !slices.Equal(got.Args, tc.args) {
				t.Fatalf("command = %+v, want paracell %v in /project", got, tc.args)
			}
		})
	}
}

func TestAdapter_AC5_終了コードが0以外なら標準エラーの内容を付けたエラーを返す(t *testing.T) {
	cases := []struct {
		name    string
		call    func(Adapter) error
		command string
	}{
		{"StartTicket", func(a Adapter) error { return a.StartTicket(context.Background(), ticket) }, "start ticket 3007"},
		{"FinishTicket", func(a Adapter) error { return a.FinishTicket(context.Background(), ticket) }, "finish ticket 3007"},
		{"AbandonTicket", func(a Adapter) error { return a.AbandonTicket(context.Background(), ticket) }, "abandon ticket 3007"},
		{"DropTicket", func(a Adapter) error { return a.DropTicket(context.Background(), ticket) }, "dequeue ticket 3007"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			failure := errors.New("exit status 1: issues 40 modify the files it creates")
			adapter := Adapter{Runner: &fakeRunner{err: failure}, Root: "/project"}

			err := tc.call(adapter)

			if !errors.Is(err, failure) || !strings.Contains(err.Error(), tc.command) || !strings.Contains(err.Error(), "issues 40 modify the files it creates") {
				t.Fatalf("%s error = %v, want %q with the standard error", tc.name, err, tc.command)
			}
		})
	}
}

func TestAdapter_AC5_実際のコマンドが失敗したら標準エラーの内容をエラーに含める(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\necho \"issues 40 modify the files it creates\" >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(bin, "paracell"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	adapter := Adapter{Runner: command.ExecRunner{}, Root: t.TempDir()}

	err := adapter.AbandonTicket(context.Background(), ticket)

	if err == nil || !strings.Contains(err.Error(), "issues 40 modify the files it creates") {
		t.Fatalf("AbandonTicket error = %v, want the standard error of paracell", err)
	}
	if got := strings.Count(err.Error(), "paracell abandon 3007"); got != 1 {
		t.Fatalf("AbandonTicket error = %v, want the command line once, got %d times", err, got)
	}
}

func TestAdapter_AC5_TicketWorkdirはコマンドを呼ばずにセルのディレクトリを返す(t *testing.T) {
	runner := &fakeRunner{}
	adapter := Adapter{Runner: runner, Root: "/project"}

	workdir := adapter.TicketWorkdir(ticket)

	if workdir != filepath.Join("/project", ".paracell", "cells", "3007") {
		t.Fatalf("TicketWorkdir = %q, want /project/.paracell/cells/3007", workdir)
	}
	if len(runner.commands) != 0 {
		t.Fatalf("commands = %+v, want none", runner.commands)
	}
}
