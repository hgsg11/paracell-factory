package githubpr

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

// dirRunner answers gh pr view by the directory it runs in. A directory
// without an answer has no pull request.
type dirRunner struct {
	outputs map[string]string
	errs    map[string]error
	dirs    []string
}

func (r *dirRunner) Output(_ context.Context, cmd command.Command) (string, error) {
	r.dirs = append(r.dirs, cmd.Dir)
	if err := r.errs[cmd.Dir]; err != nil {
		return "", err
	}
	if output, ok := r.outputs[cmd.Dir]; ok {
		return output, nil
	}
	return "", errors.New("gh pr view: exit status 1: no pull requests found for branch \"feat/7\"")
}

// newCell makes a Cell directory whose worktrees are at the given paths under
// it. "." makes the Cell directory itself a worktree.
func newCell(t *testing.T, worktrees ...string) string {
	t.Helper()
	cell := t.TempDir()
	for _, worktree := range worktrees {
		dir := filepath.Join(cell, worktree)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: /repo/.git/worktrees/x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(cell, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	return cell
}

func TestFindPullRequest_AC1_セルの中のworktreeで見つかった1つのPRのリポジトリと番号を返す(t *testing.T) {
	cell := newCell(t, "app", "web")
	runner := &dirRunner{outputs: map[string]string{
		filepath.Join(cell, "web"): `{"number":42,"url":"https://github.com/o/web/pull/42"}`,
	}}

	lookup, err := Adapter{Runner: runner}.FindPullRequest(context.Background(), cell)

	if err != nil || lookup != (port.PullRequestLookup{Found: true, Repository: "o/web", Number: 42}) {
		t.Fatalf("FindPullRequest = %+v, %v; want o/web#42", lookup, err)
	}
	if want := []string{filepath.Join(cell, "app"), filepath.Join(cell, "web")}; !slices.Equal(runner.dirs, want) {
		t.Fatalf("gh ran in %v, want each worktree %v", runner.dirs, want)
	}
}

func TestFindPullRequest_AC1_セルのディレクトリがworktreeならそこで探す(t *testing.T) {
	cell := newCell(t, ".")
	runner := &fakeRunner{outputs: []string{`{"number":42,"url":"https://github.com/o/r/pull/42"}`}}

	lookup, err := Adapter{Runner: runner}.FindPullRequest(context.Background(), cell)

	if err != nil || lookup != (port.PullRequestLookup{Found: true, Repository: "o/r", Number: 42}) {
		t.Fatalf("FindPullRequest = %+v, %v; want o/r#42", lookup, err)
	}
	if len(runner.commands) != 1 || runner.commands[0].Dir != cell || !slices.Equal(runner.commands[0].Args, []string{"pr", "view", "--json", "number,url"}) {
		t.Fatalf("commands = %+v, want gh pr view in the Cell directory", runner.commands)
	}
}

func TestFindPullRequest_AC1_どのworktreeにもPRがなければ見つからないと返す(t *testing.T) {
	cell := newCell(t, "app", filepath.Join("repos", "web"))
	runner := &dirRunner{}

	lookup, err := Adapter{Runner: runner}.FindPullRequest(context.Background(), cell)

	if err != nil || lookup.Found {
		t.Fatalf("FindPullRequest = %+v, %v; want not found", lookup, err)
	}
	if want := []string{filepath.Join(cell, "app"), filepath.Join(cell, "repos", "web")}; !slices.Equal(runner.dirs, want) {
		t.Fatalf("gh ran in %v, want %v", runner.dirs, want)
	}
}

func TestFindPullRequest_AC1_worktreeがなければghを呼ばずに見つからないと返す(t *testing.T) {
	runner := &dirRunner{}

	lookup, err := Adapter{Runner: runner}.FindPullRequest(context.Background(), newCell(t))

	if err != nil || lookup.Found || len(runner.dirs) != 0 {
		t.Fatalf("FindPullRequest = %+v, %v, gh ran in %v; want not found without gh", lookup, err, runner.dirs)
	}
}

func TestFindPullRequest_AC1_2つ以上のPRが見つかればエラーにする(t *testing.T) {
	cell := newCell(t, "app", "web")
	runner := &dirRunner{outputs: map[string]string{
		filepath.Join(cell, "app"): `{"number":7,"url":"https://github.com/o/app/pull/7"}`,
		filepath.Join(cell, "web"): `{"number":42,"url":"https://github.com/o/web/pull/42"}`,
	}}

	lookup, err := Adapter{Runner: runner}.FindPullRequest(context.Background(), cell)

	if err == nil || lookup.Found || !strings.Contains(err.Error(), "o/app#7") || !strings.Contains(err.Error(), "o/web#42") {
		t.Fatalf("FindPullRequest = %+v, %v; want an error naming both pull requests", lookup, err)
	}
}

func TestFindPullRequest_AC1_ほかのエラーは見つからないとせずに返す(t *testing.T) {
	failure := errors.New("gh pr view: exit status 1: could not resolve host")
	adapter := Adapter{Runner: &fakeRunner{err: failure}}

	lookup, err := adapter.FindPullRequest(context.Background(), newCell(t, "."))

	if !errors.Is(err, failure) || lookup.Found {
		t.Fatalf("FindPullRequest = %+v, %v; want the gh error", lookup, err)
	}
}

func TestFindPullRequest_AC1_不正なJSONやURLはエラーにする(t *testing.T) {
	for _, output := range []string{"not json", `{"number":42,"url":"https://github.com/o/r/issues/42"}`, `{"number":42}`} {
		adapter := Adapter{Runner: &fakeRunner{outputs: []string{output}}}

		lookup, err := adapter.FindPullRequest(context.Background(), newCell(t, "."))

		if err == nil || lookup.Found {
			t.Errorf("FindPullRequest with %s = %+v, %v; want an error", output, lookup, err)
		}
	}
}

func TestPullRequestState_AC1_PRのリポジトリと番号でgh_pr_viewを呼び状態だけを読んで返す(t *testing.T) {
	runner := &fakeRunner{outputs: []string{`{"state":"OPEN"}`}}
	adapter := Adapter{Runner: runner}

	state, err := adapter.PullRequestState(context.Background(), "o/web", 9)

	if err != nil || state != port.PullRequestOpen {
		t.Fatalf("PullRequestState = %q, %v; want OPEN", state, err)
	}
	want := []string{"pr", "view", "9", "--repo", "o/web", "--json", "state"}
	if runner.commands[0].Name != "gh" || !slices.Equal(runner.commands[0].Args, want) {
		t.Fatalf("command = %+v, want gh %v", runner.commands[0], want)
	}
}

func TestPullRequestState_AC1_ghの失敗をPR付きで返す(t *testing.T) {
	failure := errors.New("gh: not logged in")
	adapter := Adapter{Runner: &fakeRunner{err: failure}}

	_, err := adapter.PullRequestState(context.Background(), "o/r", 9)

	if !errors.Is(err, failure) || !strings.Contains(err.Error(), "o/r#9") {
		t.Fatalf("error = %v, want the gh error with PR o/r#9", err)
	}
}

func TestPullRequestState_AC1_不正なJSONはエラーにする(t *testing.T) {
	adapter := Adapter{Runner: &fakeRunner{outputs: []string{"not json"}}}

	_, err := adapter.PullRequestState(context.Background(), "o/r", 9)

	if err == nil {
		t.Fatal("PullRequestState accepted invalid JSON")
	}
}

func TestPullRequestState_AC2_未知の状態はPR付きのエラーにする(t *testing.T) {
	adapter := Adapter{Runner: &fakeRunner{outputs: []string{`{"state":"DRAFT"}`}}}

	_, err := adapter.PullRequestState(context.Background(), "o/r", 9)

	if err == nil || !strings.Contains(err.Error(), "DRAFT") || !strings.Contains(err.Error(), "o/r#9") {
		t.Fatalf("error = %v, want the unknown state of PR o/r#9", err)
	}
}
