package claude

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/hgsg11/paracell-factory/internal/adapter/command"
	"github.com/hgsg11/paracell-factory/internal/domain/port"
)

var ticket12 = port.TicketRef{ID: "3012", Repository: "o/app", Number: 12}

type recordingRunner struct {
	output   string
	err      error
	commands []command.Command
}

func (r *recordingRunner) Output(_ context.Context, cmd command.Command) (string, error) {
	r.commands = append(r.commands, cmd)
	if cmd.Stdout != nil {
		if _, err := io.WriteString(cmd.Stdout, r.output); err != nil {
			return "", err
		}
	}
	return r.output, r.err
}

type agentLog struct {
	bytes.Buffer
	closed bool
}

func (l *agentLog) Close() error {
	l.closed = true
	return nil
}

type recordingLogs struct {
	opened map[string]*agentLog
	err    error
}

func (l *recordingLogs) ImplementLog(ticketID string, attempt int32) (io.WriteCloser, error) {
	if l.err != nil {
		return nil, l.err
	}
	if l.opened == nil {
		l.opened = map[string]*agentLog{}
	}
	log := &agentLog{}
	l.opened[fmt.Sprintf("%s/implement-%d", ticketID, attempt)] = log
	return log, nil
}

func testAdapter(runner Runner) Adapter {
	return Adapter{Runner: runner, Root: "/project", Logs: &recordingLogs{}}
}

func streamResult(text string) string {
	assistant, _ := json.Marshal(map[string]any{"type": "assistant", "message": map[string]any{"content": []map[string]string{{"type": "text", "text": "working"}}}})
	result, _ := json.Marshal(map[string]any{"type": "result", "subtype": "success", "result": text})
	return `{"type":"system","subtype":"init"}` + "\n" + string(assistant) + "\n" + string(result) + "\n"
}

func TestQueueTicket_AC1_プロジェクトルートでPARACELL_CELLを外してclaudeを動かす(t *testing.T) {
	runner := &recordingRunner{output: streamResult("queued 12\nRESULT: queued\n")}

	_, err := testAdapter(runner).QueueTicket(context.Background(), port.QueueRequest{Ticket: ticket12})

	if err != nil {
		t.Fatal(err)
	}
	cmd := runner.commands[0]
	if cmd.Dir != "/project" || cmd.Name != "claude" || cmd.Args[0] != "-p" || !strings.Contains(cmd.Args[1], "paracell-queue") || !slices.Equal(cmd.UnsetEnv, []string{"PARACELL_CELL"}) {
		t.Fatalf("command = %+v", cmd)
	}
	if cmd.Args[2] != "--allowedTools" || !strings.Contains(cmd.Args[3], "Write(//project/.paracell/plans/**)") || !strings.Contains(cmd.Args[3], "Bash(paracell queue:*)") || !strings.Contains(cmd.Args[3], "Bash(gh issue view:*)") {
		t.Fatalf("allowed tools = %v", cmd.Args[2:])
	}
}

func TestAgent_AC3_実装のagentをstream_jsonで動かし出力を試行ごとのログに書く(t *testing.T) {
	output := streamResult("Opened o/app#80.")
	runner := &recordingRunner{output: output}
	logs := &recordingLogs{}

	if _, err := (Adapter{Runner: runner, Root: "/project", Logs: logs}).Implement(context.Background(), port.ImplementRequest{Ticket: ticket12, Attempt: 2}); err != nil {
		t.Fatal(err)
	}

	args := runner.commands[0].Args
	if !slices.Equal(args[slices.Index(args, "--output-format"):][:3], streamArgs) {
		t.Fatalf("args = %q, want %q", args, streamArgs)
	}
	log := logs.opened["3012/implement-2"]
	if log == nil || log.String() != output || !log.closed || len(logs.opened) != 1 {
		t.Fatalf("logs = %+v, want only 3012/implement-2 written and closed", logs.opened)
	}
}

func TestQueueTicket_AC3_キュー登録のagentの出力は保存せずstream_jsonで動かす(t *testing.T) {
	runner := &recordingRunner{output: streamResult("RESULT: queued")}
	logs := &recordingLogs{}

	if _, err := (Adapter{Runner: runner, Root: "/project", Logs: logs}).QueueTicket(context.Background(), port.QueueRequest{Ticket: ticket12}); err != nil {
		t.Fatal(err)
	}

	cmd := runner.commands[0]
	if !slices.Equal(cmd.Args[slices.Index(cmd.Args, "--output-format"):][:3], streamArgs) || cmd.Stdout != nil || len(logs.opened) != 0 {
		t.Fatalf("command = %+v, logs = %+v; want stream-json and no log", cmd, logs.opened)
	}
}

func TestQueueTicket_AC3_RESULTはresultイベントからだけ読む(t *testing.T) {
	assistant := `{"type":"assistant","message":{"content":[{"type":"text","text":"RESULT: queued"}]}}` + "\n"
	runner := &recordingRunner{output: assistant}

	_, err := testAdapter(runner).QueueTicket(context.Background(), port.QueueRequest{Ticket: ticket12})

	if err == nil || !strings.Contains(err.Error(), "RESULT:") {
		t.Fatalf("QueueTicket = %v, want an error for a RESULT line outside the result event", err)
	}
}

func TestImplement_AC3_ログを開けなければagentを動かさずエラーにする(t *testing.T) {
	runner := &recordingRunner{}
	failure := errors.New("permission denied")
	adapter := Adapter{Runner: runner, Root: "/project", Logs: &recordingLogs{err: failure}}

	_, err := adapter.Implement(context.Background(), port.ImplementRequest{Ticket: ticket12})

	if !errors.Is(err, failure) || len(runner.commands) != 0 {
		t.Fatalf("error = %v; commands = %v", err, runner.commands)
	}
}

// claudeArgs checks that the command runs claude in the Cell of ticket12
// through `paracell enter` from the project root, and returns the arguments
// after `claude`.
func claudeArgs(t *testing.T, cmd command.Command) []string {
	t.Helper()
	prefix := []string{"enter", "3012", "--", "claude"}
	if cmd.Dir != "/project" || cmd.Name != "paracell" || len(cmd.Args) < len(prefix) || !slices.Equal(cmd.Args[:len(prefix)], prefix) {
		t.Fatalf("command = %+v, want paracell enter 3012 -- claude in /project", cmd)
	}
	return cmd.Args[len(prefix):]
}

func argsAfterStream(args []string) []string {
	return args[2+len(streamArgs):]
}

func TestImplement_AC1_チケットIDから決まるセッションIDとモデルを渡してparacell_enterでCellの中で動かす(t *testing.T) {
	runner := &recordingRunner{}

	_, err := testAdapter(runner).Implement(context.Background(), port.ImplementRequest{Ticket: ticket12, Model: "opus"})

	if err != nil {
		t.Fatal(err)
	}
	args := claudeArgs(t, runner.commands[0])
	if args[0] != "-p" || !slices.Equal(argsAfterStream(args), []string{"--session-id", SessionID(ticket12), "--model", "opus"}) {
		t.Fatalf("claude args = %q", args)
	}
}

func TestImplement_AC1_activityのリトライでは同じセッションをresumeする(t *testing.T) {
	runner := &recordingRunner{}

	_, err := testAdapter(runner).Implement(context.Background(), port.ImplementRequest{Ticket: ticket12, Attempt: 2})

	if err != nil {
		t.Fatal(err)
	}
	args := claudeArgs(t, runner.commands[0])
	if !slices.Equal(argsAfterStream(args), []string{"--resume", SessionID(ticket12)}) || !strings.Contains(args[1], "development ticket 3012") {
		t.Fatalf("claude args = %q", args)
	}
}

func TestAdapter_AC1_Implementのプロンプトにマーカーもフィードバックの節もない(t *testing.T) {
	runner := &recordingRunner{}
	adapter := testAdapter(runner)

	if _, err := adapter.Implement(context.Background(), port.ImplementRequest{Ticket: ticket12}); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range runner.commands {
		prompt := claudeArgs(t, cmd)[1]
		if strings.Contains(prompt, "<!--") || strings.Contains(prompt, "Start every comment") || strings.Contains(prompt, "feedback on your pull request") {
			t.Errorf("prompt carries a marker or feedback section:\n%s", prompt)
		}
	}
}

func TestImplement_AC1_モデルが空ならmodelを付けない(t *testing.T) {
	runner := &recordingRunner{}

	_, err := testAdapter(runner).Implement(context.Background(), port.ImplementRequest{Ticket: ticket12})

	if err != nil {
		t.Fatal(err)
	}
	if got := argsAfterStream(claudeArgs(t, runner.commands[0])); !slices.Equal(got, []string{"--session-id", SessionID(ticket12)}) {
		t.Fatalf("args = %v, want no --model", got)
	}
}

func TestAdapter_AC1_claudeの失敗をissue付きで返す(t *testing.T) {
	failure := errors.New("claude exited with status 1")
	adapter := testAdapter(&recordingRunner{err: failure})
	calls := map[string]func() error{
		"QueueTicket": func() error {
			_, err := adapter.QueueTicket(context.Background(), port.QueueRequest{Ticket: ticket12})
			return err
		},
		"Implement": func() error {
			_, err := adapter.Implement(context.Background(), port.ImplementRequest{Ticket: ticket12})
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			err := call()

			if !errors.Is(err, failure) || !strings.Contains(err.Error(), "issue o/app#12 (ticket 3012)") {
				t.Fatalf("%s error = %v, want the runner error with the issue", name, err)
			}
		})
	}
}

func TestImplement_AC5_最後のresultの本文を最後の発言として返す(t *testing.T) {
	runner := &recordingRunner{output: streamResult("Opened o/app#80.")}

	report, err := testAdapter(runner).Implement(context.Background(), port.ImplementRequest{Ticket: ticket12})

	if err != nil || report.Message != "Opened o/app#80." {
		t.Fatalf("Implement = %+v, %v; want the result text", report, err)
	}
}

func TestImplement_AC5_失敗したら最後の発言をエラーに入れる(t *testing.T) {
	failure := errors.New("exit status 1")
	assistant := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash"},{"type":"text","text":"gh needs approval, so I stop here."}]}}` + "\n"
	runner := &recordingRunner{output: assistant + "not json\n", err: failure}

	_, err := testAdapter(runner).Implement(context.Background(), port.ImplementRequest{Ticket: ticket12})

	if !errors.Is(err, failure) || !strings.Contains(err.Error(), "gh needs approval, so I stop here.") {
		t.Fatalf("Implement error = %v, want the last assistant text and the runner error", err)
	}
}

func TestQueueTicket_AC1_最後のRESULT行を結果としそれより前を理由として返す(t *testing.T) {
	cases := map[string]struct {
		output string
		want   port.QueueReport
	}{
		"登録した":      {"queued 12\nRESULT: queued\n", port.QueueReport{Result: port.QueueResultQueued, Message: "queued 12"}},
		"中身で拒否した":   {"no target names internal/x\nname the files to change\n\nRESULT: rejected\n\n", port.QueueReport{Result: port.QueueResultRejected, Message: "no target names internal/x\nname the files to change"}},
		"前提を待つ":     {"needs ticket 40 queued first\nRESULT: deferred", port.QueueReport{Result: port.QueueResultDeferred, Message: "needs ticket 40 queued first"}},
		"RESULT行だけ": {"RESULT: rejected", port.QueueReport{Result: port.QueueResultRejected}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			runner := &recordingRunner{output: streamResult(tc.output)}

			report, err := testAdapter(runner).QueueTicket(context.Background(), port.QueueRequest{Ticket: ticket12})

			if err != nil || report != tc.want {
				t.Fatalf("QueueTicket = %+v, %v; want %+v", report, err, tc.want)
			}
		})
	}
}

func TestQueueTicket_AC1_RESULT行がないか未知の結果ならエラーにする(t *testing.T) {
	for _, output := range []string{"", streamResult("queued 12"), streamResult("RESULT: queued\nlater text"), streamResult("RESULT: maybe"), "RESULT: queued"} {
		runner := &recordingRunner{output: output}

		_, err := testAdapter(runner).QueueTicket(context.Background(), port.QueueRequest{Ticket: ticket12})

		if err == nil || !strings.Contains(err.Error(), "issue o/app#12 (ticket 3012)") {
			t.Errorf("QueueTicket with output %q = %v, want an error", output, err)
		}
	}
}

func TestQueueTicket_AC1_指示文にissueの参照とパラセルのIDと動いているチケットの対応表を入れる(t *testing.T) {
	runner := &recordingRunner{output: streamResult("RESULT: queued")}
	request := port.QueueRequest{Ticket: ticket12, Running: []port.TicketRef{
		{ID: "4007", Repository: "o/web", Number: 7},
		{ID: "3009", Repository: "o/app", Number: 9},
	}}

	if _, err := testAdapter(runner).QueueTicket(context.Background(), request); err != nil {
		t.Fatal(err)
	}

	prompt := runner.commands[0].Args[1]
	for _, part := range []string{
		"GitHub issue o/app#12",
		"gh issue view 12 --repo o/app",
		"Use 3012 as the paracell ticket ID",
		"`paracell queue`",
		".paracell/plans/3012.paths",
		"`--command`",
		"paracell planned",
		"- 4007: o/web#7\n",
		"- 3009: o/app#9\n",
	} {
		if !strings.Contains(prompt, part) {
			t.Errorf("prompt does not contain %q:\n%s", part, prompt)
		}
	}
}

func TestQueueTicket_AC1_動いているチケットがなければ対応表にないと書く(t *testing.T) {
	runner := &recordingRunner{output: streamResult("RESULT: queued")}

	if _, err := testAdapter(runner).QueueTicket(context.Background(), port.QueueRequest{Ticket: ticket12}); err != nil {
		t.Fatal(err)
	}

	if prompt := runner.commands[0].Args[1]; !strings.Contains(prompt, "- (none)") {
		t.Fatalf("prompt = %s, want an empty table", prompt)
	}
}

func TestImplement_AC1_issueを読みPRの本文でissueを参照するよう指示する(t *testing.T) {
	runner := &recordingRunner{}

	if _, err := testAdapter(runner).Implement(context.Background(), port.ImplementRequest{Ticket: ticket12}); err != nil {
		t.Fatal(err)
	}

	implement := claudeArgs(t, runner.commands[0])[1]
	for _, part := range []string{"development ticket 3012", "gh issue view 12 --repo o/app", "o/app#12, in the body of the pull request", "rev-parse --abbrev-ref @{upstream}", "gh pr create"} {
		if !strings.Contains(implement, part) {
			t.Errorf("implement prompt does not contain %q:\n%s", part, implement)
		}
	}
	if strings.Contains(implement, "paracell-implement") || strings.Contains(implement, "PARACELL_CELL") {
		t.Errorf("implement prompt names the skill or the Cell check:\n%s", implement)
	}
}

func TestImplement_AC2_worktreeに移りticket_to_pr_liteを実行しcommit後にpushとPRの順で指示する(t *testing.T) {
	runner := &recordingRunner{}

	if _, err := testAdapter(runner).Implement(context.Background(), port.ImplementRequest{Ticket: ticket12}); err != nil {
		t.Fatal(err)
	}

	implement := claudeArgs(t, runner.commands[0])[1]
	steps := []string{
		"runs only `cd <worktree>`",
		"`/ticket-to-pr-lite:ticket-to-pr https://github.com/o/app/issues/12`",
		"After it commits",
		"rev-parse --abbrev-ref @{upstream}",
		"`git push -u origin HEAD`",
		"`gh pr create --repo o/app",
	}
	at := 0
	for _, step := range steps {
		index := strings.Index(implement[at:], step)
		if index < 0 {
			t.Fatalf("implement prompt does not contain %q after the previous step:\n%s", step, implement)
		}
		at += index + len(step)
	}
}

func TestImplement_AC3_ticket_to_prがなければ何も変えずPRなしで止まり理由を最後の発言で伝えるよう指示する(t *testing.T) {
	runner := &recordingRunner{}

	if _, err := testAdapter(runner).Implement(context.Background(), port.ImplementRequest{Ticket: ticket12}); err != nil {
		t.Fatal(err)
	}

	implement := claudeArgs(t, runner.commands[0])[1]
	for _, part := range []string{
		"If the worktree has no `.claude/ticket-to-pr/` directory, change nothing, do not push, do not open a pull request, and stop.",
		"Say in your last message that the repository has no `.claude/ticket-to-pr/`",
		"If it stops without committing, do not push, do not open a pull request, and stop.",
	} {
		if !strings.Contains(implement, part) {
			t.Errorf("implement prompt does not contain %q:\n%s", part, implement)
		}
	}
}

func TestImplement_AC4_cdやパイプを禁じる指示を書かない(t *testing.T) {
	runner := &recordingRunner{}

	if _, err := testAdapter(runner).Implement(context.Background(), port.ImplementRequest{Ticket: ticket12}); err != nil {
		t.Fatal(err)
	}

	implement := claudeArgs(t, runner.commands[0])[1]
	for _, part := range []string{"without `cd`", "`&&`", "pipes", "one command per Bash call"} {
		if strings.Contains(implement, part) {
			t.Errorf("implement prompt contains %q:\n%s", part, implement)
		}
	}
}

func TestSessionID_AC1_同じチケットIDなら同じUUIDで違うチケットIDなら違うUUIDになる(t *testing.T) {
	other := port.TicketRef{ID: "3013", Repository: "o/app", Number: 12}

	first, again, different := SessionID(ticket12), SessionID(ticket12), SessionID(other)

	if first != again || first == different {
		t.Fatalf("SessionID = %q, %q, %q", first, again, different)
	}
	if _, err := uuid.Parse(first); err != nil {
		t.Fatalf("SessionID %q is not a UUID: %v", first, err)
	}
}

func TestImplement_AC1_設定した権限を最初の試行とリトライの両方で渡す(t *testing.T) {
	permissions := Permissions{
		Mode:            "acceptEdits",
		AllowedTools:    []string{"Bash(git *)", "Bash(gh *)"},
		DisallowedTools: []string{"Bash(git push --force *)"},
	}
	want := []string{"--permission-mode", "acceptEdits", "--allowedTools", "Bash(git *)", "Bash(gh *)", "--disallowedTools", "Bash(git push --force *)"}
	for _, attempt := range []int32{1, 2} {
		runner := &recordingRunner{}

		_, err := Adapter{Runner: runner, Root: "/project", Logs: &recordingLogs{}, Permissions: permissions}.Implement(context.Background(), port.ImplementRequest{Ticket: ticket12, Model: "opus", Attempt: attempt})

		if err != nil {
			t.Fatal(err)
		}
		if args := runner.commands[0].Args; !slices.Equal(args[len(args)-len(want):], want) {
			t.Fatalf("attempt %d args = %q, want them to end with %q", attempt, args, want)
		}
	}
}

func TestQueueTicket_AC1_implementの権限はqueueに渡さない(t *testing.T) {
	runner := &recordingRunner{output: streamResult("RESULT: queued\n")}

	_, err := Adapter{Runner: runner, Root: "/project", Logs: &recordingLogs{}, Permissions: Permissions{Mode: "bypassPermissions"}}.QueueTicket(context.Background(), port.QueueRequest{Ticket: ticket12})

	if err != nil {
		t.Fatal(err)
	}
	if args := runner.commands[0].Args; len(args) != 4+len(streamArgs) || slices.Contains(args, "--permission-mode") {
		t.Fatalf("queue args = %q", args)
	}
}

func TestImplement_受け入れ条件を満たせなければPRをdraftで作り満たせなかった条件を本文に書くよう指示する(t *testing.T) {
	runner := &recordingRunner{}

	if _, err := testAdapter(runner).Implement(context.Background(), port.ImplementRequest{Ticket: ticket12}); err != nil {
		t.Fatal(err)
	}

	implement := claudeArgs(t, runner.commands[0])[1]
	steps := []string{
		"`git push -u origin HEAD`",
		"Check each acceptance criterion of the issue",
		"`gh pr create --repo o/app",
		"add `--draft` when any acceptance criterion is unmet",
		"list each unmet acceptance criterion with the reason in the body",
		"`gh pr ready --undo`",
	}
	at := 0
	for _, step := range steps {
		index := strings.Index(implement[at:], step)
		if index < 0 {
			t.Fatalf("implement prompt does not contain %q after the previous step:\n%s", step, implement)
		}
		at += index + len(step)
	}
}
