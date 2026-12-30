package githubpr

import (
	"context"
	"errors"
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

var ticket7 = port.TicketRef{ID: "7", Repository: "o/app", Number: 70}

func TestFindPullRequest_AC1_issueのリポジトリのopenなPRからブランチ名がチケットIDで終わる1つを返す(t *testing.T) {
	runner := &fakeRunner{outputs: []string{`[
		{"number":41,"url":"https://github.com/o/app/pull/41","headRefName":"feat/17"},
		{"number":42,"url":"https://github.com/o/app/pull/42","headRefName":"update/7"},
		{"number":43,"url":"https://github.com/o/app/pull/43","headRefName":"fix/70"}
	]`}}

	lookup, err := Adapter{Runner: runner}.FindPullRequest(context.Background(), ticket7)

	if err != nil || lookup != (port.PullRequestLookup{Found: true, Repository: "o/app", Number: 42}) {
		t.Fatalf("FindPullRequest = %+v, %v; want o/app#42", lookup, err)
	}
	want := []string{"pr", "list", "--repo", "o/app", "--state", "open", "--limit", "1000", "--json", "number,url,headRefName"}
	if len(runner.commands) != 1 || runner.commands[0].Name != "gh" || runner.commands[0].Dir != "" || !slices.Equal(runner.commands[0].Args, want) {
		t.Fatalf("commands = %+v, want gh %v outside any Cell", runner.commands, want)
	}
}

func TestFindPullRequest_AC1_ブランチ名がチケットIDだけでも見つける(t *testing.T) {
	runner := &fakeRunner{outputs: []string{`[{"number":42,"url":"https://github.com/o/app/pull/42","headRefName":"7"}]`}}

	lookup, err := Adapter{Runner: runner}.FindPullRequest(context.Background(), ticket7)

	if err != nil || lookup.Number != 42 {
		t.Fatalf("FindPullRequest = %+v, %v; want #42", lookup, err)
	}
}

func TestFindPullRequest_AC1_チケットのPRがなければ見つからないと返す(t *testing.T) {
	runner := &fakeRunner{outputs: []string{`[{"number":41,"url":"https://github.com/o/app/pull/41","headRefName":"feat/17"},{"number":44,"url":"https://github.com/o/app/pull/44","headRefName":"feat/7a"}]`}}

	lookup, err := Adapter{Runner: runner}.FindPullRequest(context.Background(), ticket7)

	if err != nil || lookup.Found {
		t.Fatalf("FindPullRequest = %+v, %v; want not found", lookup, err)
	}
}

func TestFindPullRequest_AC1_2つ以上のPRが見つかればエラーにする(t *testing.T) {
	runner := &fakeRunner{outputs: []string{`[
		{"number":7,"url":"https://github.com/o/app/pull/7","headRefName":"feat/7"},
		{"number":42,"url":"https://github.com/o/app/pull/42","headRefName":"update/7"}
	]`}}

	lookup, err := Adapter{Runner: runner}.FindPullRequest(context.Background(), ticket7)

	if err == nil || lookup.Found || !strings.Contains(err.Error(), "o/app#7") || !strings.Contains(err.Error(), "o/app#42") {
		t.Fatalf("FindPullRequest = %+v, %v; want an error naming both pull requests", lookup, err)
	}
}

func TestFindPullRequest_AC1_ghのエラーは見つからないとせずに返す(t *testing.T) {
	failure := errors.New("gh pr list: exit status 1: could not resolve host")
	adapter := Adapter{Runner: &fakeRunner{err: failure}}

	lookup, err := adapter.FindPullRequest(context.Background(), ticket7)

	if !errors.Is(err, failure) || lookup.Found {
		t.Fatalf("FindPullRequest = %+v, %v; want the gh error", lookup, err)
	}
}

func TestFindPullRequest_AC1_不正なJSONやURLはエラーにする(t *testing.T) {
	for _, output := range []string{"not json", `[{"number":42,"url":"https://github.com/o/app/issues/42","headRefName":"feat/7"}]`, `[{"number":42,"headRefName":"feat/7"}]`} {
		adapter := Adapter{Runner: &fakeRunner{outputs: []string{output}}}

		lookup, err := adapter.FindPullRequest(context.Background(), ticket7)

		if err == nil || lookup.Found {
			t.Errorf("FindPullRequest with %s = %+v, %v; want an error", output, lookup, err)
		}
	}
}

func TestMergedPullRequest_AC1_issueのリポジトリのmergedなPRからブランチ名がチケットIDで終わる最初の1つを返す(t *testing.T) {
	runner := &fakeRunner{outputs: []string{`[
		{"number":41,"url":"https://github.com/o/app/pull/41","headRefName":"feat/17"},
		{"number":42,"url":"https://github.com/o/app/pull/42","headRefName":"update/7"},
		{"number":45,"url":"https://github.com/o/app/pull/45","headRefName":"update/7"}
	]`}}

	lookup, err := Adapter{Runner: runner}.MergedPullRequest(context.Background(), ticket7)

	if err != nil || lookup != (port.PullRequestLookup{Found: true, Repository: "o/app", Number: 42}) {
		t.Fatalf("MergedPullRequest = %+v, %v; want o/app#42", lookup, err)
	}
	want := []string{"pr", "list", "--repo", "o/app", "--state", "merged", "--limit", "1000", "--json", "number,url,headRefName"}
	if len(runner.commands) != 1 || runner.commands[0].Name != "gh" || !slices.Equal(runner.commands[0].Args, want) {
		t.Fatalf("commands = %+v, want gh %v", runner.commands, want)
	}
}

func TestMergedPullRequest_AC1_チケットのmergedなPRがなければ見つからないと返す(t *testing.T) {
	runner := &fakeRunner{outputs: []string{`[{"number":41,"url":"https://github.com/o/app/pull/41","headRefName":"feat/17"}]`}}

	lookup, err := Adapter{Runner: runner}.MergedPullRequest(context.Background(), ticket7)

	if err != nil || lookup.Found {
		t.Fatalf("MergedPullRequest = %+v, %v; want not found", lookup, err)
	}
}

func TestMergedPullRequest_AC1_ghの失敗と不正なJSONはエラーにする(t *testing.T) {
	failure := errors.New("gh: not logged in")
	if _, err := (Adapter{Runner: &fakeRunner{err: failure}}).MergedPullRequest(context.Background(), ticket7); !errors.Is(err, failure) || !strings.Contains(err.Error(), "o/app#70") {
		t.Fatalf("error = %v, want the gh error with issue o/app#70", err)
	}
	if _, err := (Adapter{Runner: &fakeRunner{outputs: []string{"not json"}}}).MergedPullRequest(context.Background(), ticket7); err == nil {
		t.Fatal("MergedPullRequest accepted invalid JSON")
	}
}
