package githubsetup

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/hgsg11/paracell-factory/internal/adapter/command"
	"github.com/hgsg11/paracell-factory/internal/setup"
)

type fakeRunner struct {
	outputs  []string
	err      error
	commands []command.Command
}

func (r *fakeRunner) Output(_ context.Context, cmd command.Command) (string, error) {
	r.commands = append(r.commands, cmd)
	if r.err != nil {
		return "", r.err
	}
	output := r.outputs[0]
	r.outputs = r.outputs[1:]
	return output, nil
}

func requireCommands(t *testing.T, runner *fakeRunner, want ...[]string) {
	t.Helper()
	if len(runner.commands) != len(want) {
		t.Fatalf("commands = %+v, want %d", runner.commands, len(want))
	}
	for i, args := range want {
		if runner.commands[i].Name != "gh" || !slices.Equal(runner.commands[i].Args, args) {
			t.Fatalf("command %d = %+v, want gh %q", i, runner.commands[i], args)
		}
	}
}

func TestCopyProject_AC2_テンプレートをownerに複製し番号とURLを返す(t *testing.T) {
	runner := &fakeRunner{outputs: []string{`{"id":"PVT_x","number":12,"title":"app factory","url":"https://github.com/users/alice/projects/12"}`}}

	project, err := Adapter{Runner: runner}.CopyProject(context.Background(), setup.Template{Owner: "hgsg11", Number: 3}, "alice", "app factory")

	if err != nil || project != (setup.Project{Owner: "alice", Number: 12, URL: "https://github.com/users/alice/projects/12"}) {
		t.Fatalf("project = %+v, %v", project, err)
	}
	requireCommands(t, runner, []string{"project", "copy", "3", "--source-owner", "hgsg11", "--target-owner", "alice", "--title", "app factory", "--format", "json"})
}

func TestCopyProject_AC5_ghの失敗と読めない出力をエラーにする(t *testing.T) {
	if _, err := (Adapter{Runner: &fakeRunner{err: errors.New("boom")}}).CopyProject(context.Background(), setup.Template{Owner: "hgsg11", Number: 3}, "alice", "t"); err == nil {
		t.Fatal("want the gh error")
	}
	if _, err := (Adapter{Runner: &fakeRunner{outputs: []string{"not json"}}}).CopyProject(context.Background(), setup.Template{Owner: "hgsg11", Number: 3}, "alice", "t"); err == nil {
		t.Fatal("want a read error")
	}
}

func TestLinkProject_AC2_プロジェクトをリポジトリにつなぐ(t *testing.T) {
	runner := &fakeRunner{outputs: []string{""}}

	err := Adapter{Runner: runner}.LinkProject(context.Background(), setup.Project{Owner: "alice", Number: 12}, "alice/app")

	if err != nil {
		t.Fatal(err)
	}
	requireCommands(t, runner, []string{"project", "link", "12", "--owner", "alice", "--repo", "alice/app"})
}

func TestCreateLabelIfMissing_AC2_ラベルがなければ作る(t *testing.T) {
	runner := &fakeRunner{outputs: []string{`[{"name":"要対応済み"}]`, ""}}

	created, err := Adapter{Runner: runner}.CreateLabelIfMissing(context.Background(), "alice/app", "要対応")

	if err != nil || !created {
		t.Fatalf("created = %v, %v; want true", created, err)
	}
	requireCommands(t, runner,
		[]string{"label", "list", "--repo", "alice/app", "--search", "要対応", "--limit", "1000", "--json", "name"},
		[]string{"label", "create", "要対応", "--repo", "alice/app", "--color", labelColor, "--description", labelDescription},
	)
}

func TestCreateLabelIfMissing_AC2_ラベルがすでにあれば何もしない(t *testing.T) {
	runner := &fakeRunner{outputs: []string{`[{"name":"要対応"}]`}}

	created, err := Adapter{Runner: runner}.CreateLabelIfMissing(context.Background(), "alice/app", "要対応")

	if err != nil || created {
		t.Fatalf("created = %v, %v; want false", created, err)
	}
	if len(runner.commands) != 1 {
		t.Fatalf("commands = %+v, want only the list", runner.commands)
	}
}
