package setup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hgsg11/paracell-factory/internal/config"
)

type fakeBoard struct {
	calls        []string
	failAt       string
	labelCreated bool
}

func (b *fakeBoard) step(call string) error {
	b.calls = append(b.calls, call)
	if b.failAt == call {
		return errors.New(call + " failed")
	}
	return nil
}

func (b *fakeBoard) CopyProject(_ context.Context, template Template, owner string, title string) (Project, error) {
	if err := b.step("copy " + template.Owner + " " + owner + " " + title); err != nil {
		return Project{}, err
	}
	return Project{Owner: owner, Number: 12, URL: "https://github.com/users/" + owner + "/projects/12"}, nil
}

func (b *fakeBoard) LinkProject(_ context.Context, project Project, repository string) error {
	return b.step("link " + project.URL + " " + repository)
}

func (b *fakeBoard) CreateLabelIfMissing(_ context.Context, repository string, label string) (bool, error) {
	if err := b.step("label " + repository + " " + label); err != nil {
		return false, err
	}
	return b.labelCreated, nil
}

func workspace(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ParacellFileName), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func request(t *testing.T, root string) Request {
	t.Helper()
	req, err := NewRequest(root, "alice/app", "", "", DefaultTemplate())
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func TestExecute_AC2_プロジェクトの複製とリンクとラベルの作成を順に呼び設定ファイルを書く(t *testing.T) {
	root := workspace(t)
	board := &fakeBoard{labelCreated: true}

	result, err := InitWorkspaceUseCase{Board: board}.Execute(context.Background(), request(t, root))

	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"copy hgsg11 alice app factory",
		"link https://github.com/users/alice/projects/12 alice/app",
		"label alice/app 要対応",
	}
	if !slices.Equal(board.calls, want) {
		t.Fatalf("calls = %q, want %q", board.calls, want)
	}
	configPath := filepath.Join(root, config.FileName)
	if result != (Result{ProjectURL: "https://github.com/users/alice/projects/12", ConfigPath: configPath}) {
		t.Fatalf("result = %+v", result)
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Tickets.Project != (config.Project{Owner: "alice", Number: 12}) {
		t.Fatalf("project = %+v, want alice/12", cfg.Tickets.Project)
	}
}

func TestExecute_AC4_paracell_yamlがないかparacell_factory_yamlがあれば何も作らずエラーにする(t *testing.T) {
	cases := map[string]struct {
		files   []string
		message string
	}{
		"paracell.yamlがない":         {nil, "run paracell-factory init in a paracell workspace, the directory that holds paracell.yaml"},
		"paracell-factory.yamlがある": {[]string{ParacellFileName, config.FileName}, "paracell-factory.yaml already exists; paracell-factory init does not overwrite it"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			for _, file := range tc.files {
				if err := os.WriteFile(filepath.Join(root, file), []byte("kept\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			board := &fakeBoard{}

			_, err := InitWorkspaceUseCase{Board: board}.Execute(context.Background(), request(t, root))

			if err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("error = %v, want %q", err, tc.message)
			}
			if len(board.calls) != 0 {
				t.Fatalf("calls = %q, want none", board.calls)
			}
			content, err := os.ReadFile(filepath.Join(root, config.FileName))
			if tc.files == nil && !os.IsNotExist(err) {
				t.Fatalf("paracell-factory.yaml was written (read error: %v)", err)
			}
			if tc.files != nil && string(content) != "kept\n" {
				t.Fatalf("paracell-factory.yaml was overwritten: %q", content)
			}
		})
	}
}

func TestExecute_AC5_途中で失敗したらそれまでに作ったものを示して止まる(t *testing.T) {
	cases := map[string]struct {
		failAt  string
		created string
		calls   int
	}{
		"複製で失敗":  {"copy hgsg11 alice app factory", "created before it stopped (not deleted): nothing", 1},
		"リンクで失敗": {"link https://github.com/users/alice/projects/12 alice/app", "created before it stopped (not deleted): project https://github.com/users/alice/projects/12", 2},
		"ラベルで失敗": {"label alice/app 要対応", "created before it stopped (not deleted): project https://github.com/users/alice/projects/12, link from alice/app to the project", 3},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			root := workspace(t)
			board := &fakeBoard{failAt: tc.failAt, labelCreated: true}

			_, err := InitWorkspaceUseCase{Board: board}.Execute(context.Background(), request(t, root))

			if err == nil || !strings.Contains(err.Error(), "paracell-factory init stopped") || !strings.Contains(err.Error(), tc.failAt+" failed") || !strings.HasSuffix(err.Error(), tc.created) {
				t.Fatalf("error = %v, want it to end with %q", err, tc.created)
			}
			if len(board.calls) != tc.calls {
				t.Fatalf("calls = %q, want %d", board.calls, tc.calls)
			}
			if _, err := os.Stat(filepath.Join(root, config.FileName)); !os.IsNotExist(err) {
				t.Fatalf("paracell-factory.yaml exists (stat error: %v)", err)
			}
		})
	}
}

func TestExecute_AC5_設定ファイルを書けなければ作ったラベルまで示して止まる(t *testing.T) {
	root := workspace(t)
	board := &fakeBoard{labelCreated: true}
	if err := os.Chmod(root, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(root, 0o700) })

	_, err := InitWorkspaceUseCase{Board: board}.Execute(context.Background(), request(t, root))

	if err == nil || !strings.HasSuffix(err.Error(), "link from alice/app to the project, label 要対応 in alice/app") {
		t.Fatalf("error = %v, want the project, link, and label", err)
	}
}

func TestExecute_AC2_ラベルがすでにあれば作ったものに数えない(t *testing.T) {
	root := workspace(t)
	if err := os.Chmod(root, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(root, 0o700) })

	_, err := InitWorkspaceUseCase{Board: &fakeBoard{labelCreated: false}}.Execute(context.Background(), request(t, root))

	if err == nil || strings.Contains(err.Error(), "label 要対応 in") {
		t.Fatalf("error = %v, want no created label", err)
	}
}

func TestNewRequest_ownerとtitleの既定値はリポジトリのownerとリポジトリ名factory(t *testing.T) {
	req, err := NewRequest("/w", " alice/app ", "", "", DefaultTemplate())
	if err != nil || req != (Request{Root: "/w", Repository: "alice/app", Owner: "alice", Title: "app factory", Template: Template{Owner: "hgsg11", Number: DefaultTemplateNumber}}) {
		t.Fatalf("request = %+v, %v", req, err)
	}
	custom, err := NewRequest("/w", "alice/app", "bob", "Board", Template{Owner: "carol", Number: 4})
	if err != nil || custom.Owner != "bob" || custom.Title != "Board" || custom.Template != (Template{Owner: "carol", Number: 4}) {
		t.Fatalf("request = %+v, %v", custom, err)
	}
}

func TestNewRequest_リポジトリがowner_nameでなければエラーにする(t *testing.T) {
	for _, repository := range []string{"", "app", "/app", "alice/", "alice/app/x"} {
		if _, err := NewRequest("/w", repository, "", "", DefaultTemplate()); err == nil || !strings.Contains(err.Error(), "repository must be <owner>/<name>") {
			t.Errorf("NewRequest(%q) error = %v", repository, err)
		}
	}
}

func TestParseTemplate_ownerと番号を読み不正ならエラーにする(t *testing.T) {
	template, err := ParseTemplate("carol/4")
	if err != nil || template != (Template{Owner: "carol", Number: 4}) {
		t.Fatalf("template = %+v, %v", template, err)
	}
	for _, value := range []string{"", "carol", "/4", "carol/", "carol/x", "carol/0", "carol/4/5"} {
		if _, err := ParseTemplate(value); err == nil || !strings.Contains(err.Error(), "template must be <owner>/<number>") {
			t.Errorf("ParseTemplate(%q) error = %v", value, err)
		}
	}
}
