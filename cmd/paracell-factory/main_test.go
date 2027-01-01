package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/hgsg11/paracell-factory/internal/adapter/claude"
	"github.com/hgsg11/paracell-factory/internal/adapter/command"
	"github.com/hgsg11/paracell-factory/internal/adapter/eventlog"
	factoryconfig "github.com/hgsg11/paracell-factory/internal/config"
	"github.com/hgsg11/paracell-factory/internal/domain/port"
	"github.com/hgsg11/paracell-factory/internal/setup"
	"go.temporal.io/sdk/log"
)

func TestParseConnection_フラグで接続先を受け取る(t *testing.T) {
	flags, err := parseConnection([]string{"--task-queue", "q", "--address", "temporal:7233", "--namespace", "ns"})

	if err != nil {
		t.Fatal(err)
	}
	if flags != (Connection{Address: "temporal:7233", Namespace: "ns", TaskQueue: "q"}) {
		t.Fatalf("flags = %+v", flags)
	}
}

func TestParseConnection_引数なしでも受け付ける(t *testing.T) {
	flags, err := parseConnection(nil)

	if err != nil || flags != (Connection{}) {
		t.Fatalf("flags = %+v, err = %v", flags, err)
	}
}

func TestParseConnection_重複不足未知のフラグと空の値をusageのエラーにする(t *testing.T) {
	for _, args := range [][]string{
		{"--address"},
		{"--address", "a", "--address", "b"},
		{"--port", "7233"},
		{"--namespace", ""},
	} {
		if _, err := parseConnection(args); err == nil || !strings.Contains(err.Error(), "usage: paracell-factory") {
			t.Errorf("parseConnection(%q) error = %v", args, err)
		}
	}
}

func TestResolveConnection_接続先はフラグ環境変数既定値の順に決まる(t *testing.T) {
	env := map[string]string{"TEMPORAL_ADDRESS": "env:7233", "TEMPORAL_NAMESPACE": "env-ns"}
	getenv := func(name string) string { return env[name] }

	got := resolveConnection(Connection{Namespace: "flag-ns"}, getenv)

	if want := (Connection{Address: "env:7233", Namespace: "flag-ns", TaskQueue: "paracell-factory"}); got != want {
		t.Fatalf("connection = %+v, want %+v", got, want)
	}
	allEnv := map[string]string{"TEMPORAL_ADDRESS": "env:7233", "TEMPORAL_NAMESPACE": "env-ns", "PARACELL_FACTORY_TASK_QUEUE": "env-q"}
	flags := Connection{Address: "flag:7233", Namespace: "flag-ns", TaskQueue: "flag-q"}
	if got := resolveConnection(flags, func(name string) string { return allEnv[name] }); got != flags {
		t.Fatalf("connection with every flag = %+v, want the flags", got)
	}
	queueOnly := func(name string) string { return map[string]string{"PARACELL_FACTORY_TASK_QUEUE": "env-q"}[name] }
	if got := resolveConnection(Connection{}, queueOnly); got.TaskQueue != "env-q" {
		t.Fatalf("task queue = %q, want it from PARACELL_FACTORY_TASK_QUEUE", got.TaskQueue)
	}
	if got := resolveConnection(Connection{}, func(string) string { return "" }); got != (Connection{Address: "localhost:7233", Namespace: "default", TaskQueue: "paracell-factory"}) {
		t.Fatalf("default connection = %+v", got)
	}
}

func writeWorkspaceFiles(t *testing.T, root string, names ...string) {
	t.Helper()
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(root, name), []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRun_paracell_yamlかparacell_factory_yamlのないディレクトリではワークスペースで起動するよう求めて止まる(t *testing.T) {
	for _, present := range [][]string{nil, {"paracell.yaml"}, {"paracell-factory.yaml"}} {
		root := t.TempDir()
		writeWorkspaceFiles(t, root, present...)

		err := run(t.Context(), []string{"--address", "127.0.0.1:1"}, root)

		if err == nil || !strings.Contains(err.Error(), "start paracell-factory in a paracell workspace, the directory that holds paracell.yaml and paracell-factory.yaml") {
			t.Errorf("with %v, error = %v, want the paracell workspace error", present, err)
		}
	}
}

func TestRun_ワークスペースなら設定ファイルをTemporalに接続する前に読む(t *testing.T) {
	root := t.TempDir()
	writeWorkspaceFiles(t, root, "paracell.yaml", "paracell-factory.yaml")

	err := run(t.Context(), []string{"--address", "127.0.0.1:1"}, root)

	if err == nil || strings.Contains(err.Error(), "paracell workspace") || !strings.Contains(err.Error(), "tickets.") {
		t.Fatalf("error = %v, want a factory config error", err)
	}
}

func TestResolveRoot_ルートはPARACELL_ROOTがあればそれでなければ今いるディレクトリ(t *testing.T) {
	getwd := func() (string, error) { return "/work", nil }

	fromEnv, err := resolveRoot(func(name string) string { return map[string]string{"PARACELL_ROOT": "/project"}[name] }, getwd)
	if err != nil || fromEnv != "/project" {
		t.Fatalf("root = %q, err = %v, want /project", fromEnv, err)
	}
	fromWorkdir, err := resolveRoot(func(string) string { return "" }, getwd)
	if err != nil || fromWorkdir != "/work" {
		t.Fatalf("root = %q, err = %v, want /work", fromWorkdir, err)
	}
	if _, err := resolveRoot(func(string) string { return "" }, func() (string, error) { return "", errors.New("gone") }); err == nil || !strings.Contains(err.Error(), "gone") {
		t.Fatalf("error = %v, want the getwd error", err)
	}
}

func TestRun_不正なフラグは設定ファイルを読む前にusageのエラーにする(t *testing.T) {
	err := run(t.Context(), []string{"--port", "7233"}, t.TempDir())

	if err == nil || !strings.Contains(err.Error(), "usage: paracell-factory") {
		t.Fatalf("error = %v, want the usage", err)
	}
}

func TestReadme_入れ方と設定と起動のしかたを書いている(t *testing.T) {
	content, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	readme := string(content)

	install := section(readme, "## インストール\n")
	startup := section(readme, "## 起動する\n")

	for _, fragment := range []string{
		"https://github.com/hgsg11/paracell-factory/releases",
		"paracell-factory_<os>_<arch>.tar.gz",
		"go install github.com/hgsg11/paracell-factory/cmd/paracell-factory@latest",
	} {
		if !strings.Contains(install, fragment) {
			t.Errorf("the install section does not contain %q", fragment)
		}
	}
	for _, fragment := range []string{
		"`paracell.yaml` の隣に `paracell-factory.yaml` を置く",
		"project: ",
		"`tickets.repository` は使わなくなりました",
		"maxImplementing: ",
		"`PARACELL_ROOT`",
		"```sh\n   paracell-factory\n   ```",
	} {
		if !strings.Contains(startup, fragment) {
			t.Errorf("the startup section does not contain %q", fragment)
		}
	}
}

func TestReadme_paracell_factoryからの移り方を書いている(t *testing.T) {
	content, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	migration := section(string(content), "## `paracell factory` から移る\n")

	for _, step := range []string{
		`temporal workflow list --query 'WorkflowType = "ticket" AND ExecutionStatus = "Running"'`,
		"終わるのを待つ",
		`temporal workflow terminate --query 'WorkflowType = "ticket" AND ExecutionStatus = "Running"'`,
		"終了させたチケットは人が仕上げる",
	} {
		if !strings.Contains(migration, step) {
			t.Errorf("the migration section does not contain %q", step)
		}
	}
}

func section(text string, heading string) string {
	body, _, _ := strings.Cut(after(text, heading), "\n## ")
	return body
}

func after(text string, heading string) string {
	_, rest, found := strings.Cut(text, heading)
	if !found {
		return ""
	}
	return rest
}

func TestReadme_チケットのIDと入れ替えの手順を書いている(t *testing.T) {
	content, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	readme := string(content)
	ids := section(readme, "## チケットの ID\n")
	migration := section(readme, "## issue の番号を ID にしていた factory から移る\n")

	for _, fragment := range []string{"`fullDatabaseId`", "`implement-<ID>`", "memo", "temporal workflow list", "<owner>/<repo>#<番号>"} {
		if !strings.Contains(ids, fragment) {
			t.Errorf("the ticket ID section does not contain %q", fragment)
		}
	}
	for _, fragment := range []string{"temporal workflow terminate", "paracell done", "paracell dequeue", "`tickets.repository`"} {
		if !strings.Contains(migration, fragment) {
			t.Errorf("the migration section does not contain %q", fragment)
		}
	}
}

func TestRunLog_AC6_チケットのイベントとagentのログのパスを出す(t *testing.T) {
	root := t.TempDir()
	store := newLogStore(root)
	agentLog, err := store.ImplementLog("7001", 1)
	if err != nil {
		t.Fatal(err)
	}
	agentLog.Close()
	logger := eventlog.NewLogger(store, log.NewStructuredLogger(slog.New(slog.DiscardHandler)))
	logger.Info("activity", "result", "completed", "workflow", "dispatch", "activity", "StartTicket", "ticket", "7001")
	logger.Info("activity", "result", "completed", "workflow", "dispatch", "activity", "StartTicket", "ticket", "7002")
	var stdout bytes.Buffer

	if err := runLog(&stdout, []string{"7001"}, root); err != nil {
		t.Fatal(err)
	}

	output := stdout.String()
	for _, part := range []string{`"activity":"StartTicket"`, `"session":"` + claude.SessionID(port.TicketRef{ID: "7001"}) + `"`, filepath.Join(eventlog.Dir(root), "tickets", "7001", "implement-1.jsonl")} {
		if !strings.Contains(output, part) {
			t.Errorf("output does not contain %q:\n%s", part, output)
		}
	}
	if strings.Contains(output, `"ticket":"7002"`) {
		t.Errorf("output holds a line of another ticket:\n%s", output)
	}
}

func TestRun_AC6_logはチケットIDがひとつでなければusageのエラーにしログがなければエラーにする(t *testing.T) {
	root := t.TempDir()
	for _, args := range [][]string{{"log"}, {"log", "1", "2"}, {"log", ""}} {
		if err := run(context.Background(), args, root); err == nil || !strings.Contains(err.Error(), "usage: paracell-factory log <ticket-id>") {
			t.Errorf("run(%q) = %v, want the log usage", args, err)
		}
	}
	if err := run(context.Background(), []string{"log", "7009"}, root); err == nil || !strings.Contains(err.Error(), "no logs of ticket 7009") {
		t.Fatalf("run(log 7009) = %v, want no logs", err)
	}
}

type fakeBoard struct {
	calls []string
}

func (b *fakeBoard) CopyProject(_ context.Context, template setup.Template, owner string, title string) (setup.Project, error) {
	b.calls = append(b.calls, "copy "+template.Owner+" "+owner+" "+title)
	return setup.Project{Owner: owner, Number: 5, URL: "https://github.com/users/" + owner + "/projects/5"}, nil
}

func (b *fakeBoard) LinkProject(_ context.Context, project setup.Project, repository string) error {
	b.calls = append(b.calls, "link "+repository)
	return nil
}

func (b *fakeBoard) CreateLabelIfMissing(_ context.Context, repository string, label string) (bool, error) {
	b.calls = append(b.calls, "label "+label)
	return true, nil
}

func TestParseInit_AC2_フラグを読みテンプレートを変えられる(t *testing.T) {
	request, err := parseInit([]string{"--repo", "alice/app", "--owner", "bob", "--title", "Board", "--template", "carol/4"}, "/w")

	if err != nil {
		t.Fatal(err)
	}
	if request != (setup.Request{Root: "/w", Repository: "alice/app", Owner: "bob", Title: "Board", Template: setup.Template{Owner: "carol", Number: 4}}) {
		t.Fatalf("request = %+v", request)
	}
	defaults, err := parseInit([]string{"--repo", "alice/app"}, "/w")
	if err != nil || defaults.Template != setup.DefaultTemplate() || defaults.Owner != "alice" || defaults.Title != "app factory" {
		t.Fatalf("request = %+v, %v", defaults, err)
	}
}

func TestParseInit_AC4_repoがないか不正なフラグならusageのエラーにする(t *testing.T) {
	for _, args := range [][]string{nil, {"--owner", "bob"}, {"--repo"}, {"--repo", "a/b", "--repo", "a/c"}, {"--repo", "a/b", "--port", "1"}, {"--repo", ""}} {
		if _, err := parseInit(args, "/w"); err == nil || !strings.Contains(err.Error(), "usage: paracell-factory init --repo <owner/name>") {
			t.Errorf("parseInit(%q) error = %v", args, err)
		}
	}
	if _, err := parseInit([]string{"--repo", "a/b", "--template", "x"}, "/w"); err == nil || !strings.Contains(err.Error(), "template must be <owner>/<number>") {
		t.Fatalf("error = %v, want the template error", err)
	}
}

func TestRunInit_AC2_ボードとラベルと設定ファイルを作りURLと次にすることを出す(t *testing.T) {
	root := t.TempDir()
	writeWorkspaceFiles(t, root, "paracell.yaml")
	board := &fakeBoard{}
	var stdout bytes.Buffer

	if err := runInit(t.Context(), &stdout, board, []string{"--repo", "alice/app"}, root); err != nil {
		t.Fatal(err)
	}

	if want := []string{"copy hgsg11 alice app factory", "link alice/app", "label 要対応"}; strings.Join(board.calls, "|") != strings.Join(want, "|") {
		t.Fatalf("calls = %q, want %q", board.calls, want)
	}
	for _, part := range []string{"https://github.com/users/alice/projects/5", filepath.Join(root, "paracell-factory.yaml"), "  2. start Temporal and run paracell-factory"} {
		if !strings.Contains(stdout.String(), part) {
			t.Errorf("output does not contain %q:\n%s", part, stdout.String())
		}
	}
}

func TestRunInit_AC7_Item_closedをoffにする案内を出さない(t *testing.T) {
	root := t.TempDir()
	writeWorkspaceFiles(t, root, "paracell.yaml")
	var stdout bytes.Buffer

	if err := runInit(t.Context(), &stdout, &fakeBoard{}, []string{"--repo", "alice/app"}, root); err != nil {
		t.Fatal(err)
	}

	if strings.Contains(stdout.String(), "Item closed") {
		t.Errorf("output still asks to turn off Item closed:\n%s", stdout.String())
	}
}

func TestRun_AC4_initはparacell_yamlのないディレクトリでは何も作らず止まる(t *testing.T) {
	root := t.TempDir()

	err := run(t.Context(), []string{"init", "--repo", "alice/app"}, root)

	if err == nil || !strings.Contains(err.Error(), "run paracell-factory init in a paracell workspace") {
		t.Fatalf("error = %v, want the workspace error", err)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Fatalf("root holds %v, want nothing", entries)
	}
}

func TestReadme_AC6_テンプレートのプロジェクトとinitの使い方を書いている(t *testing.T) {
	content, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	initSection := section(string(content), "## すぐ使い始める（`paracell-factory init`）\n")

	for _, fragment := range []string{
		"https://github.com/users/hgsg11/projects/" + strconv.Itoa(setup.DefaultTemplateNumber),
		"gh project copy",
		"paracell-factory init --repo <owner>/<name>",
		"--owner",
		"--title",
		"--template <owner>/<番号>",
		"要対応",
		"消しません",
		"gh auth refresh -s project",
	} {
		if !strings.Contains(initSection, fragment) {
			t.Errorf("the init section does not contain %q", fragment)
		}
	}
}

func TestReadme_ログの置き場所とlogコマンドを書いている(t *testing.T) {
	content, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	readme := string(content)

	for _, fragment := range []string{".paracell-factory/logs/", "events/YYYYMMDD.jsonl", "implement-<n>.jsonl", "interceptor", "paracell-factory log <ID>"} {
		if !strings.Contains(readme, fragment) {
			t.Errorf("README does not contain %q", fragment)
		}
	}
	for _, removed := range []string{"tickets/<ID>/events.jsonl", "queue.jsonl"} {
		if strings.Contains(readme, removed) {
			t.Errorf("README still mentions %q", removed)
		}
	}
}

func TestReadme_AC7_Item_closedをoffにする案内を外しマージ済みの列と移行の手順を書いている(t *testing.T) {
	content, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	readme := string(content)
	initSection := section(readme, "## すぐ使い始める（`paracell-factory init`）\n")
	migration := section(readme, "## 「Done」の列を使っていた factory から移る\n")

	if strings.Contains(initSection, "を off にして") || strings.Contains(initSection, "Workflows で off") {
		t.Errorf("the init section still asks to turn off Item closed:\n%s", initSection)
	}
	for _, fragment := range []string{"マージ済み", "1 日以内", "done: マージ済み"} {
		if !strings.Contains(readme, fragment) {
			t.Errorf("README does not contain %q", fragment)
		}
	}
	for _, fragment := range []string{"「Done」を「マージ済み」に改名", "`tickets.status.done: Done`"} {
		if !strings.Contains(migration, fragment) {
			t.Errorf("the migration section does not contain %q", fragment)
		}
	}
}

func TestRules_AC7_マージ済みの列の片付けを書きItem_closedをoffにする案内がない(t *testing.T) {
	content, err := os.ReadFile("../../.claude/rules/factory.md")
	if err != nil {
		t.Fatal(err)
	}
	rules := string(content)

	for _, fragment := range []string{"`MergedTickets`", "「マージ済み」", "within the last", "other than as not planned", "`paracell done` for each merged ticket without\n  moving its card"} {
		if !strings.Contains(rules, fragment) {
			t.Errorf("the rules do not contain %q", fragment)
		}
	}
	if strings.Contains(rules, "turn off") || strings.Contains(rules, "を off にして") {
		t.Errorf("the rules ask to turn off Item closed:\n%s", rules)
	}
}

func TestReadme_ボードだけに状態を持たせるworkflowと入れ替えの手順を書いている(t *testing.T) {
	content, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	readme := string(content)
	migration := section(readme, "## `ticket-<ID>` とイベントでつないでいた factory から移る\n")

	for _, schedule := range []string{"`paracell-enqueue`", "`paracell-dispatch`", "`paracell-finish`", "`paracell-withdraw`", "`paracell-not-planned`"} {
		if !strings.Contains(readme, schedule) {
			t.Errorf("README does not mention schedule %s", schedule)
		}
	}
	for _, fragment := range []string{"temporal workflow terminate", "temporal schedule delete --schedule-id paracell-dispatch", "`implement.reviewPollInterval`"} {
		if !strings.Contains(migration, fragment) {
			t.Errorf("the migration section does not contain %q", fragment)
		}
	}
}

func TestNewTicketTracker_AC2_ボードのadapterに時計を渡す(t *testing.T) {
	tickets := factoryconfig.Tickets{StatusField: "Status", FailureLabel: "要対応"}

	tracker := newTicketTracker(command.ExecRunner{}, tickets)

	if tracker.Now == nil {
		t.Fatal("newTicketTracker left Now unset; MergedTickets needs the clock")
	}
	if tracker.StatusField != "Status" || tracker.FailureLabel != "要対応" {
		t.Fatalf("newTicketTracker = %+v, want the configured status field and failure label", tracker)
	}
}
