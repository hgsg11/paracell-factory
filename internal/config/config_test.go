package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hgsg11/paracell-factory/internal/adapter/githubproject"
)

const minimalTickets = "tickets:\n  provider: github\n  project:\n    owner: hgsg11\n    number: 1\n"

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), FileName)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func newColumns(t *testing.T, planning, ready, queued, implementing, inReview, done, notPlanned string) githubproject.Columns {
	t.Helper()
	columns, err := githubproject.NewColumns(planning, ready, queued, implementing, inReview, done, notPlanned)
	if err != nil {
		t.Fatal(err)
	}
	return columns
}

func TestLoad_AC6_すべての項目を読む(t *testing.T) {
	path := writeConfig(t, `tickets:
  provider: github
  project:
    owner: hgsg11
    number: 1
  status:
    field: Stage
    planning: Planning
    ready: Ready
    queued: Queued
    implementing: Implementing
    inReview: In review
    done: Shipped
    notPlanned: Won't do
  failureLabel: needs-human
dispatch:
  maxImplementing: 5
implement:
  model: opus
  reviewPollInterval: 90s
  permissionMode: acceptEdits
  allowedTools:
    - "Bash(git *)"
    - Edit
  disallowedTools:
    - "Bash(git push --force *)"
`)

	cfg, err := Load(path)

	if err != nil {
		t.Fatal(err)
	}
	if cfg.Tickets.Project != (Project{Owner: "hgsg11", Number: 1}) || cfg.Tickets.StatusField != "Stage" || cfg.Tickets.FailureLabel != "needs-human" {
		t.Fatalf("tickets = %+v", cfg.Tickets)
	}
	if want := newColumns(t, "Planning", "Ready", "Queued", "Implementing", "In review", "Shipped", "Won't do"); cfg.Tickets.Columns != want {
		t.Fatalf("columns = %+v, want %+v", cfg.Tickets.Columns, want)
	}
	if cfg.Dispatch.MaxImplementing != 5 || cfg.Implement.Model != "opus" {
		t.Fatalf("dispatch = %+v, implement = %+v", cfg.Dispatch, cfg.Implement)
	}
	permissions := cfg.Implement.Permissions
	if permissions.Mode != "acceptEdits" || !slices.Equal(permissions.AllowedTools, []string{"Bash(git *)", "Edit"}) || !slices.Equal(permissions.DisallowedTools, []string{"Bash(git push --force *)"}) {
		t.Fatalf("permissions = %+v", permissions)
	}
}

func TestLoad_AC6_省略した項目は既定値になる(t *testing.T) {
	path := writeConfig(t, minimalTickets)

	cfg, err := Load(path)

	if err != nil {
		t.Fatal(err)
	}
	if cfg.Tickets.FailureLabel != "要対応" || cfg.Tickets.StatusField != "Status" {
		t.Fatalf("failureLabel = %q, status field = %q; want 要対応 and Status", cfg.Tickets.FailureLabel, cfg.Tickets.StatusField)
	}
	if want := newColumns(t, "計画中", "実装待ち", "キュー済み", "実装中", "PRレビュー中", "マージ済み", "実装対象外"); cfg.Tickets.Columns != want {
		t.Fatalf("columns = %+v, want %+v", cfg.Tickets.Columns, want)
	}
	if cfg.Dispatch.MaxImplementing != 3 {
		t.Fatalf("defaults = %+v; want maxImplementing 3", cfg.Dispatch)
	}
	if cfg.Implement.Model != "" {
		t.Fatalf("model = %q, want empty", cfg.Implement.Model)
	}
	if p := cfg.Implement.Permissions; p.Mode != "" || p.AllowedTools != nil || p.DisallowedTools != nil {
		t.Fatalf("permissions = %+v, want none", p)
	}
}

func TestLoad_AC1_doneを省略すればマージ済みで書けばその名前になる(t *testing.T) {
	omitted := writeConfig(t, minimalTickets)
	written := writeConfig(t, minimalTickets+"  status:\n    done: Shipped\n")

	omittedCfg, omittedErr := Load(omitted)
	writtenCfg, writtenErr := Load(written)

	if omittedErr != nil || writtenErr != nil {
		t.Fatalf("errors = %v, %v", omittedErr, writtenErr)
	}
	if want := newColumns(t, "計画中", "実装待ち", "キュー済み", "実装中", "PRレビュー中", "マージ済み", "実装対象外"); omittedCfg.Tickets.Columns != want {
		t.Fatalf("columns without done = %+v, want %+v", omittedCfg.Tickets.Columns, want)
	}
	if want := newColumns(t, "計画中", "実装待ち", "キュー済み", "実装中", "PRレビュー中", "Shipped", "実装対象外"); writtenCfg.Tickets.Columns != want {
		t.Fatalf("columns with done = %+v, want %+v", writtenCfg.Tickets.Columns, want)
	}
}

func TestLoad_AC6_空白だけの失敗ラベルは既定値になる(t *testing.T) {
	path := writeConfig(t, minimalTickets+"  failureLabel: \"  \"\n")

	cfg, err := Load(path)

	if err != nil || cfg.Tickets.FailureLabel != "要対応" {
		t.Fatalf("failureLabel = %q, %v; want 要対応", cfg.Tickets.FailureLabel, err)
	}
}

func TestLoad_AC6_不正な設定を拒否する(t *testing.T) {
	project := "  project:\n    owner: hgsg11\n    number: 1\n"
	cases := map[string]struct {
		content string
		message string
	}{
		"providerがgithub以外": {"tickets:\n  provider: gitlab\n" + project, "tickets.provider"},
		"providerがない":       {"tickets:\n" + project, "tickets.provider"},
		"projectがない":        {"tickets:\n  provider: github\n", "tickets.project.owner"},
		"projectの番号がない":     {"tickets:\n  provider: github\n  project:\n    owner: hgsg11\n", "tickets.project.number"},
		"Statusの値が重なる":      {minimalTickets + "  status:\n    queued: 実装中\n", "tickets.status"},
		"選択条件は持たない":         {minimalTickets + "  select:\n    labels: [ready]\n", "select"},
		"failedLabelは持たない":  {minimalTickets + "  failedLabel: factory-failed\n", "failedLabel"},
		"maxImplementingが0": {minimalTickets + "dispatch:\n  maxImplementing: 0\n", "dispatch.maxImplementing"},
		"maxImplementingが負": {minimalTickets + "dispatch:\n  maxImplementing: -1\n", "dispatch.maxImplementing"},
		"templateは持たない":     {minimalTickets + "template: self\n", "template"},
		"permissionModeが不明": {minimalTickets + "implement:\n  permissionMode: yolo\n", `implement.permissionMode must be one of acceptEdits, auto, bypassPermissions, manual, dontAsk, plan, got "yolo"`},
		"allowedToolsに空":    {minimalTickets + "implement:\n  allowedTools: [Edit, \"\"]\n", "implement.allowedTools[1] is empty"},
		"disallowedToolsに空": {minimalTickets + "implement:\n  disallowedTools: [\" \"]\n", "implement.disallowedTools[0] is empty"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			path := writeConfig(t, tc.content)

			_, err := Load(path)

			if err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("Load error = %v, want it to mention %q", err, tc.message)
			}
		})
	}
}

func TestLoad_AC6_ファイルがなければエラーにする(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), FileName))

	if err == nil || !strings.Contains(err.Error(), "read factory config") {
		t.Fatalf("Load error = %v", err)
	}
}

func TestWriteNew_AC3_書いた設定をLoadで読むとプロジェクトと既定値になる(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)

	if err := WriteNew(path, Project{Owner: "alice", Number: 7}); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)

	if err != nil {
		t.Fatal(err)
	}
	if cfg.Tickets.Project != (Project{Owner: "alice", Number: 7}) || cfg.Tickets.StatusField != "Status" || cfg.Tickets.FailureLabel != "要対応" {
		t.Fatalf("tickets = %+v", cfg.Tickets)
	}
	if want := newColumns(t, "計画中", "実装待ち", "キュー済み", "実装中", "PRレビュー中", "マージ済み", "実装対象外"); cfg.Tickets.Columns != want {
		t.Fatalf("columns = %+v, want %+v", cfg.Tickets.Columns, want)
	}
	if cfg.Dispatch.MaxImplementing != 3 {
		t.Fatalf("dispatch = %+v, want maxImplementing 3", cfg.Dispatch)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, unused := range []string{"repository", "reviewPollInterval"} {
		if strings.Contains(string(content), unused) {
			t.Errorf("written config contains the unused key %s:\n%s", unused, content)
		}
	}
}

func TestWriteNew_AC4_ファイルがすでにあれば上書きせずエラーにする(t *testing.T) {
	path := writeConfig(t, minimalTickets)

	err := WriteNew(path, Project{Owner: "alice", Number: 7})

	if err == nil || !strings.Contains(err.Error(), "create factory config") {
		t.Fatalf("WriteNew error = %v, want a create error", err)
	}
	if content, _ := os.ReadFile(path); string(content) != minimalTickets {
		t.Fatalf("config was overwritten:\n%s", content)
	}
}

func TestWriteNew_AC3_不正なプロジェクトなら何も書かずエラーにする(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)

	err := WriteNew(path, Project{Owner: "alice", Number: 0})

	if err == nil || !strings.Contains(err.Error(), "tickets.project.number") {
		t.Fatalf("WriteNew error = %v, want the project number error", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("config exists (stat error: %v)", err)
	}
}

func TestLoad_AC6_tickets_repositoryを書いた古い設定も読み込み値は使わない(t *testing.T) {
	for _, repository := range []string{"hgsg11/paracell", "\"  \""} {
		path := writeConfig(t, "tickets:\n  provider: github\n  repository: "+repository+"\n  project:\n    owner: hgsg11\n    number: 1\n")

		cfg, err := Load(path)

		if err != nil || cfg.Tickets.Project != (Project{Owner: "hgsg11", Number: 1}) {
			t.Fatalf("Load with repository %s = %+v, %v; want the project and no error", repository, cfg.Tickets, err)
		}
	}
}

func TestLoad_AC6_implement_reviewPollIntervalを書いた古い設定も読み込み値は使わない(t *testing.T) {
	for _, interval := range []string{"90s", "soon"} {
		path := writeConfig(t, minimalTickets+"implement:\n  model: opus\n  reviewPollInterval: "+interval+"\n")

		cfg, err := Load(path)

		if err != nil || cfg.Implement.Model != "opus" {
			t.Fatalf("Load with reviewPollInterval %s = %+v, %v; want the model and no error", interval, cfg.Implement, err)
		}
	}
}
