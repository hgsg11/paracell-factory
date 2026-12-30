package githubsetup

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/hgsg11/paracell-factory/internal/adapter/command"
	"github.com/hgsg11/paracell-factory/internal/setup"
)

const (
	labelColor       = "D93F0B"
	labelDescription = "paracell-factory が止まり、人の対応を待っているチケット"
)

type Runner interface {
	Output(ctx context.Context, command command.Command) (string, error)
}

type Adapter struct {
	Runner Runner
}

var _ setup.Board = Adapter{}

type copiedProjectRecord struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
}

type labelRecord struct {
	Name string `json:"name"`
}

func (a Adapter) CopyProject(ctx context.Context, template setup.Template, owner string, title string) (setup.Project, error) {
	output, err := a.Runner.Output(ctx, command.Command{Name: "gh", Args: []string{
		"project", "copy", strconv.Itoa(template.Number),
		"--source-owner", template.Owner,
		"--target-owner", owner,
		"--title", title,
		"--format", "json",
	}})
	if err != nil {
		return setup.Project{}, err
	}
	var record copiedProjectRecord
	if err := json.Unmarshal([]byte(output), &record); err != nil {
		return setup.Project{}, fmt.Errorf("read the copied project: %w", err)
	}
	return setup.Project{Owner: owner, Number: record.Number, URL: record.URL}, nil
}

func (a Adapter) LinkProject(ctx context.Context, project setup.Project, repository string) error {
	_, err := a.Runner.Output(ctx, command.Command{Name: "gh", Args: []string{
		"project", "link", strconv.Itoa(project.Number), "--owner", project.Owner, "--repo", repository,
	}})
	return err
}

func (a Adapter) CreateLabelIfMissing(ctx context.Context, repository string, label string) (bool, error) {
	output, err := a.Runner.Output(ctx, command.Command{Name: "gh", Args: []string{
		"label", "list", "--repo", repository, "--search", label, "--limit", "1000", "--json", "name",
	}})
	if err != nil {
		return false, fmt.Errorf("list labels: %w", err)
	}
	var records []labelRecord
	if err := json.Unmarshal([]byte(output), &records); err != nil {
		return false, fmt.Errorf("read labels: %w", err)
	}
	for _, record := range records {
		if record.Name == label {
			return false, nil
		}
	}
	if _, err := a.Runner.Output(ctx, command.Command{Name: "gh", Args: []string{
		"label", "create", label, "--repo", repository, "--color", labelColor, "--description", labelDescription,
	}}); err != nil {
		return false, err
	}
	return true, nil
}
