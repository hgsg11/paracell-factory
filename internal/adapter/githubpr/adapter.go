package githubpr

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"unicode"

	"github.com/hgsg11/paracell-factory/internal/adapter/command"
	"github.com/hgsg11/paracell-factory/internal/domain/port"
)

type Runner interface {
	Output(ctx context.Context, command command.Command) (string, error)
}

type Adapter struct {
	Runner Runner
}

var _ port.CodeReviewPort = Adapter{}

type pullRequestListRecord struct {
	Number      int    `json:"number"`
	URL         string `json:"url"`
	HeadRefName string `json:"headRefName"`
}

// FindPullRequest looks for the open pull request of the ticket in the
// repository that holds its issue: a ticket changes that one repository.
// paracell names the branch of a Cell <prefix><ticket-id>, so the pull request
// is the one whose head branch ends with the ticket ID. The factory does not
// know the prefix or the Cell directory. More than one is an error.
func (a Adapter) FindPullRequest(ctx context.Context, ticket port.TicketRef) (port.PullRequestLookup, error) {
	name := ticketName(ticket)
	found, err := a.ticketPullRequests(ctx, ticket, "open")
	if err != nil {
		return port.PullRequestLookup{}, err
	}
	switch len(found) {
	case 0:
		return port.PullRequestLookup{}, nil
	case 1:
		return found[0], nil
	default:
		numbers := make([]string, 0, len(found))
		for _, lookup := range found {
			numbers = append(numbers, fmt.Sprintf("%s#%d", lookup.Repository, lookup.Number))
		}
		return port.PullRequestLookup{}, fmt.Errorf("%s has %d open pull requests (%s); a ticket has one", name, len(found), strings.Join(numbers, ", "))
	}
}

// MergedPullRequest looks for a merged pull request of the ticket the same
// way as FindPullRequest. A ticket is done once one of its pull requests is
// merged, so it returns the first one it finds.
func (a Adapter) MergedPullRequest(ctx context.Context, ticket port.TicketRef) (port.PullRequestLookup, error) {
	found, err := a.ticketPullRequests(ctx, ticket, "merged")
	if err != nil || len(found) == 0 {
		return port.PullRequestLookup{}, err
	}
	return found[0], nil
}

func (a Adapter) ticketPullRequests(ctx context.Context, ticket port.TicketRef, state string) ([]port.PullRequestLookup, error) {
	name := ticketName(ticket)
	output, err := a.Runner.Output(ctx, command.Command{Name: "gh", Args: []string{
		"pr", "list", "--repo", ticket.Repository, "--state", state, "--limit", "1000", "--json", "number,url,headRefName",
	}})
	if err != nil {
		return nil, fmt.Errorf("list pull requests for %s: %w", name, err)
	}
	var records []pullRequestListRecord
	if err := json.Unmarshal([]byte(output), &records); err != nil {
		return nil, fmt.Errorf("read pull requests for %s: %w", name, err)
	}
	var found []port.PullRequestLookup
	for _, record := range records {
		if !isTicketBranch(record.HeadRefName, ticket.ID) {
			continue
		}
		repository, err := repositoryOf(record.URL)
		if err != nil {
			return nil, fmt.Errorf("read pull requests for %s: %w", name, err)
		}
		found = append(found, port.PullRequestLookup{Found: true, Repository: repository, Number: record.Number})
	}
	return found, nil
}

func ticketName(ticket port.TicketRef) string {
	return fmt.Sprintf("%s#%d (ticket %s)", ticket.Repository, ticket.Number, ticket.ID)
}

// isTicketBranch reports whether the branch is <prefix><ticket-id>. The
// character before the ID must not be a letter or a digit, so that ticket 7
// does not match the branch of ticket 17.
func isTicketBranch(branch string, ticketID string) bool {
	prefix, found := strings.CutSuffix(branch, ticketID)
	if !found {
		return false
	}
	if prefix == "" {
		return true
	}
	last := rune(prefix[len(prefix)-1])
	return !unicode.IsLetter(last) && !unicode.IsDigit(last)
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
