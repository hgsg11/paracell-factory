package setup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/hgsg11/paracell-factory/internal/config"
)

const (
	DefaultTemplateOwner  = "hgsg11"
	DefaultTemplateNumber = 3
	ParacellFileName      = "paracell.yaml"
	titleSuffix           = " factory"
)

type Template struct {
	Owner  string
	Number int
}

type Project struct {
	Owner  string
	Number int
	URL    string
}

type Board interface {
	CopyProject(ctx context.Context, template Template, owner string, title string) (Project, error)
	LinkProject(ctx context.Context, project Project, repository string) error
	CreateLabelIfMissing(ctx context.Context, repository string, label string) (bool, error)
}

type Request struct {
	Root       string
	Repository string
	Owner      string
	Title      string
	Template   Template
}

type Result struct {
	ProjectURL string
	ConfigPath string
}

func DefaultTemplate() Template {
	return Template{Owner: DefaultTemplateOwner, Number: DefaultTemplateNumber}
}

func ParseTemplate(value string) (Template, error) {
	owner, number, found := strings.Cut(strings.TrimSpace(value), "/")
	parsed, err := strconv.Atoi(number)
	if !found || owner == "" || err != nil || parsed < 1 {
		return Template{}, fmt.Errorf("template must be <owner>/<number>, got %q", value)
	}
	return Template{Owner: owner, Number: parsed}, nil
}

func NewRequest(root string, repository string, owner string, title string, template Template) (Request, error) {
	repositoryOwner, name, found := strings.Cut(strings.TrimSpace(repository), "/")
	if !found || repositoryOwner == "" || name == "" || strings.Contains(name, "/") {
		return Request{}, fmt.Errorf("repository must be <owner>/<name>, got %q", repository)
	}
	if template.Owner == "" || template.Number < 1 {
		return Request{}, fmt.Errorf("template must have an owner and a number of at least 1, got %+v", template)
	}
	return Request{
		Root:       root,
		Repository: repositoryOwner + "/" + name,
		Owner:      firstNonEmpty(strings.TrimSpace(owner), repositoryOwner),
		Title:      firstNonEmpty(strings.TrimSpace(title), name+titleSuffix),
		Template:   template,
	}, nil
}

type InitWorkspaceUseCase struct {
	Board Board
}

func (u InitWorkspaceUseCase) Execute(ctx context.Context, request Request) (Result, error) {
	configPath := filepath.Join(request.Root, config.FileName)
	if err := requireNewWorkspace(request.Root, configPath); err != nil {
		return Result{}, err
	}
	var created []string
	project, err := u.Board.CopyProject(ctx, request.Template, request.Owner, request.Title)
	if err != nil {
		return Result{}, stopped(fmt.Errorf("copy the template project %s/%d: %w", request.Template.Owner, request.Template.Number, err), created)
	}
	created = append(created, "project "+project.URL)
	if err := u.Board.LinkProject(ctx, project, request.Repository); err != nil {
		return Result{}, stopped(fmt.Errorf("link the project %s to %s: %w", project.URL, request.Repository, err), created)
	}
	created = append(created, fmt.Sprintf("link from %s to the project", request.Repository))
	labelCreated, err := u.Board.CreateLabelIfMissing(ctx, request.Repository, config.DefaultFailureLabel)
	if err != nil {
		return Result{}, stopped(fmt.Errorf("create the label %s in %s: %w", config.DefaultFailureLabel, request.Repository, err), created)
	}
	if labelCreated {
		created = append(created, fmt.Sprintf("label %s in %s", config.DefaultFailureLabel, request.Repository))
	}
	if err := config.WriteNew(configPath, config.Project{Owner: project.Owner, Number: project.Number}); err != nil {
		return Result{}, stopped(err, created)
	}
	return Result{ProjectURL: project.URL, ConfigPath: configPath}, nil
}

func requireNewWorkspace(root string, configPath string) error {
	paracellPath := filepath.Join(root, ParacellFileName)
	if _, err := os.Stat(paracellPath); errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("run paracell-factory init in a paracell workspace, the directory that holds %s: %s is missing", ParacellFileName, paracellPath)
	} else if err != nil {
		return fmt.Errorf("check the paracell workspace %s: %w", root, err)
	}
	if _, err := os.Stat(configPath); err == nil {
		return fmt.Errorf("%s already exists; paracell-factory init does not overwrite it", configPath)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("check %s: %w", configPath, err)
	}
	return nil
}

func stopped(err error, created []string) error {
	made := "nothing"
	if len(created) > 0 {
		made = strings.Join(created, ", ")
	}
	return fmt.Errorf("paracell-factory init stopped: %w\ncreated before it stopped (not deleted): %s", err, made)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
