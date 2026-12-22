package githubpr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/hgsg11/paracell-factory/internal/adapter/command"
	"github.com/hgsg11/paracell-factory/internal/domain/port"
)

const noPullRequestMessage = "no pull requests found"

type Runner interface {
	Output(ctx context.Context, command command.Command) (string, error)
}

type Adapter struct {
	Runner Runner
}

var _ port.CodeReviewPort = Adapter{}

type pullRequestRecord struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
	State  string `json:"state"`
}

// FindPullRequest looks for the pull request of the branch checked out in each
// worktree of the Cell: the Cell directory when it is a worktree, and each
// directory under it that holds .git. A ticket changes one repository, so more
// than one pull request is an error.
func (a Adapter) FindPullRequest(ctx context.Context, workdir string) (port.PullRequestLookup, error) {
	worktrees, err := findWorktrees(workdir)
	if err != nil {
		return port.PullRequestLookup{}, fmt.Errorf("find the worktrees of %s: %w", workdir, err)
	}
	var found []port.PullRequestLookup
	for _, worktree := range worktrees {
		lookup, err := a.viewPullRequest(ctx, worktree)
		if err != nil {
			return port.PullRequestLookup{}, err
		}
		if lookup.Found && !containsPullRequest(found, lookup) {
			found = append(found, lookup)
		}
	}
	switch len(found) {
	case 0:
		return port.PullRequestLookup{}, nil
	case 1:
		return found[0], nil
	default:
		names := make([]string, 0, len(found))
		for _, lookup := range found {
			names = append(names, fmt.Sprintf("%s#%d", lookup.Repository, lookup.Number))
		}
		return port.PullRequestLookup{}, fmt.Errorf("the worktrees of %s have %d pull requests (%s); a ticket changes one repository", workdir, len(found), strings.Join(names, ", "))
	}
}

func (a Adapter) viewPullRequest(ctx context.Context, worktree string) (port.PullRequestLookup, error) {
	output, err := a.Runner.Output(ctx, command.Command{Dir: worktree, Name: "gh", Args: []string{"pr", "view", "--json", "number,url"}})
	if err != nil {
		if strings.Contains(err.Error(), noPullRequestMessage) {
			return port.PullRequestLookup{}, nil
		}
		return port.PullRequestLookup{}, fmt.Errorf("find pull request of %s: %w", worktree, err)
	}
	var record pullRequestRecord
	if err := json.Unmarshal([]byte(output), &record); err != nil {
		return port.PullRequestLookup{}, fmt.Errorf("read pull request of %s: %w", worktree, err)
	}
	repository, err := repositoryOf(record.URL)
	if err != nil {
		return port.PullRequestLookup{}, fmt.Errorf("read pull request of %s: %w", worktree, err)
	}
	return port.PullRequestLookup{Found: true, Repository: repository, Number: record.Number}, nil
}

func containsPullRequest(found []port.PullRequestLookup, lookup port.PullRequestLookup) bool {
	for _, existing := range found {
		if strings.EqualFold(existing.Repository, lookup.Repository) && existing.Number == lookup.Number {
			return true
		}
	}
	return false
}

// repositoryOf returns <owner>/<repo> from a pull request URL such as
// https://github.com/<owner>/<repo>/pull/<number>.
func repositoryOf(pullRequestURL string) (string, error) {
	parsed, err := url.Parse(pullRequestURL)
	if err != nil {
		return "", fmt.Errorf("pull request url %q: %w", pullRequestURL, err)
	}
	segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(segments) != 4 || segments[0] == "" || segments[1] == "" || segments[2] != "pull" {
		return "", fmt.Errorf("pull request url %q is not .../<owner>/<repo>/pull/<number>", pullRequestURL)
	}
	return segments[0] + "/" + segments[1], nil
}

func findWorktrees(workdir string) ([]string, error) {
	if isWorktree(workdir) {
		return []string{workdir}, nil
	}
	var worktrees []string
	err := filepath.WalkDir(workdir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() || path == workdir {
			return nil
		}
		if isWorktree(path) {
			worktrees = append(worktrees, path)
			return filepath.SkipDir
		}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return worktrees, err
}

func isWorktree(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil
}

func (a Adapter) PullRequestState(ctx context.Context, repository string, number int) (port.PullRequestState, error) {
	name := fmt.Sprintf("%s#%d", repository, number)
	output, err := a.Runner.Output(ctx, command.Command{Name: "gh", Args: []string{"pr", "view", strconv.Itoa(number), "--repo", repository, "--json", "state"}})
	if err != nil {
		return "", fmt.Errorf("view pull request %s: %w", name, err)
	}
	var record pullRequestRecord
	if err := json.Unmarshal([]byte(output), &record); err != nil {
		return "", fmt.Errorf("read pull request %s: %w", name, err)
	}
	state, err := port.NewPullRequestState(record.State)
	if err != nil {
		return "", fmt.Errorf("read pull request %s: %w", name, err)
	}
	return state, nil
}
