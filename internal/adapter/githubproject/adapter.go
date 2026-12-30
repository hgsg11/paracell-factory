package githubproject

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hgsg11/paracell-factory/internal/adapter/command"
	"github.com/hgsg11/paracell-factory/internal/domain/port"
)

const boardQuery = `query($owner: String!, $number: Int!, $field: String!, $cursor: String) {
  user(login: $owner) {
    projectV2(number: $number) {
      id
      field(name: $field) { ... on ProjectV2SingleSelectField { id options { id name } } }
      items(first: 100, after: $cursor) {
        pageInfo { hasNextPage endCursor }
        nodes {
          id
          fieldValueByName(name: $field) { ... on ProjectV2ItemFieldSingleSelectValue { name } }
          content {
            ... on Issue {
              fullDatabaseId
              number
              createdAt
              closedAt
              state
              stateReason
              repository { nameWithOwner }
              labels(first: 100) { nodes { name } }
            }
          }
        }
      }
    }
  }
}`

const moveCardMutation = `mutation($project: ID!, $item: ID!, $field: ID!, $option: String!) {
  updateProjectV2ItemFieldValue(input: {projectId: $project, itemId: $item, fieldId: $field, value: {singleSelectOptionId: $option}}) {
    projectV2Item { id }
  }
}`

type Runner interface {
	Output(ctx context.Context, command command.Command) (string, error)
}

type Columns struct {
	planning     string
	ready        string
	queued       string
	implementing string
	inReview     string
	done         string
	notPlanned   string
}

func NewColumns(planning, ready, queued, implementing, inReview, done, notPlanned string) (Columns, error) {
	columns := Columns{
		planning:     strings.TrimSpace(planning),
		ready:        strings.TrimSpace(ready),
		queued:       strings.TrimSpace(queued),
		implementing: strings.TrimSpace(implementing),
		inReview:     strings.TrimSpace(inReview),
		done:         strings.TrimSpace(done),
		notPlanned:   strings.TrimSpace(notPlanned),
	}
	seen := map[string]bool{}
	for _, name := range []string{columns.planning, columns.ready, columns.queued, columns.implementing, columns.inReview, columns.done, columns.notPlanned} {
		if name == "" {
			return Columns{}, errors.New("board column names must not be empty")
		}
		if seen[name] {
			return Columns{}, fmt.Errorf("board column %q is used for more than one stage", name)
		}
		seen[name] = true
	}
	return columns, nil
}

// Adapter reads every issue on the board, whatever its repository, and gives
// each one the issue's fullDatabaseId as its ticket ID. That number is unique
// across GitHub and stays the same while the issue exists.
type Adapter struct {
	Runner        Runner
	Owner         string
	ProjectNumber int
	StatusField   string
	Columns       Columns
	FailureLabel  string
	// Now returns the current time. It is time.Now when nil.
	Now func() time.Time
}

var _ port.TicketTrackerPort = Adapter{}

// mergedCleanupWindow is how long after its issue closed a card in the done
// column is still returned by MergedTickets. It keeps the number of
// paracell done calls from growing with the cards in the done column.
const mergedCleanupWindow = 24 * time.Hour

type issueState string

const (
	issueOpen               issueState = "open"
	issueClosed             issueState = "closed"
	issueClosedAsNotPlanned issueState = "closed-not-planned"
)

func newIssueState(state string, reason string) (issueState, error) {
	switch state {
	case "OPEN":
		return issueOpen, nil
	case "CLOSED":
		switch reason {
		case "NOT_PLANNED":
			return issueClosedAsNotPlanned, nil
		case "", "COMPLETED", "DUPLICATE":
			return issueClosed, nil
		}
		return "", fmt.Errorf("unknown reason %q for a closed issue", reason)
	default:
		return "", fmt.Errorf("unknown issue state %q", state)
	}
}

type boardIssue struct {
	ticket    port.TicketRef
	column    string
	state     issueState
	labels    []string
	createdAt time.Time
	closedAt  time.Time
}

type boardResponse struct {
	Data struct {
		User struct {
			ProjectV2 *struct {
				ID    string `json:"id"`
				Field *struct {
					ID      string `json:"id"`
					Options []struct {
						ID   string `json:"id"`
						Name string `json:"name"`
					} `json:"options"`
				} `json:"field"`
				Items struct {
					PageInfo struct {
						HasNextPage bool   `json:"hasNextPage"`
						EndCursor   string `json:"endCursor"`
					} `json:"pageInfo"`
					Nodes []boardItemRecord `json:"nodes"`
				} `json:"items"`
			} `json:"projectV2"`
		} `json:"user"`
	} `json:"data"`
}

type boardItemRecord struct {
	ID     string `json:"id"`
	Status *struct {
		Name string `json:"name"`
	} `json:"fieldValueByName"`
	Content struct {
		DatabaseID  databaseID `json:"fullDatabaseId"`
		Number      int        `json:"number"`
		CreatedAt   time.Time  `json:"createdAt"`
		ClosedAt    *time.Time `json:"closedAt"`
		State       string     `json:"state"`
		StateReason string     `json:"stateReason"`
		Repository  struct {
			NameWithOwner string `json:"nameWithOwner"`
		} `json:"repository"`
		Labels struct {
			Nodes []labelRecord `json:"nodes"`
		} `json:"labels"`
	} `json:"content"`
}

// databaseID reads a GraphQL BigInt, which GitHub sends as a JSON string, and
// also accepts a JSON number.
type databaseID string

func (d *databaseID) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		*d = ""
		return nil
	}
	var text string
	if err := json.Unmarshal(data, &text); err == nil {
		*d = databaseID(text)
		return nil
	}
	var number json.Number
	if err := json.Unmarshal(data, &number); err != nil {
		return fmt.Errorf("fullDatabaseId %s is neither a string nor a number", data)
	}
	*d = databaseID(number.String())
	return nil
}

type labelRecord struct {
	Name string `json:"name"`
}

type board struct {
	projectID string
	fieldID   string
	options   map[string]string
	items     []boardItemRecord
}

// ReadyTickets returns the open issues in the ready column without the
// failure label, oldest first.
func (a Adapter) ReadyTickets(ctx context.Context) ([]port.TicketRef, error) {
	issues, err := a.boardIssues(ctx)
	if err != nil {
		return nil, err
	}
	var ready []boardIssue
	for _, issue := range issues {
		if issue.state == issueOpen && issue.column == a.Columns.ready && !a.isFailed(issue.labels) {
			ready = append(ready, issue)
		}
	}
	sort.SliceStable(ready, func(i, j int) bool {
		return ready[i].createdAt.Before(ready[j].createdAt)
	})
	tickets := make([]port.TicketRef, 0, len(ready))
	for _, issue := range ready {
		tickets = append(tickets, issue.ticket)
	}
	return tickets, nil
}

// QueuedTickets returns the open issues in the queued column in board order.
func (a Adapter) QueuedTickets(ctx context.Context) ([]port.TicketRef, error) {
	return a.ticketsWhere(ctx, func(issue boardIssue) bool {
		return issue.state == issueOpen && issue.column == a.Columns.queued
	})
}

// ImplementingTickets returns every card in the implementing column, whatever
// the state of its issue: each one holds a started Cell.
func (a Adapter) ImplementingTickets(ctx context.Context) ([]port.TicketRef, error) {
	return a.ticketsWhere(ctx, func(issue boardIssue) bool {
		return issue.column == a.Columns.implementing
	})
}

// InReviewTickets returns the cards in the in-review column whose issue is
// not closed as not planned. Merging a pull request that closes the issue
// closes it as completed, so a closed issue is still in review.
func (a Adapter) InReviewTickets(ctx context.Context) ([]port.TicketRef, error) {
	return a.ticketsWhere(ctx, func(issue boardIssue) bool {
		return issue.state != issueClosedAsNotPlanned && issue.column == a.Columns.inReview
	})
}

// MergedTickets returns the cards in the done column whose issue closed,
// other than as not planned, within the last day. The column alone tells
// that the pull request merged: a card a person moved there counts too.
func (a Adapter) MergedTickets(ctx context.Context) ([]port.TicketRef, error) {
	since := a.now().Add(-mergedCleanupWindow)
	return a.ticketsWhere(ctx, func(issue boardIssue) bool {
		return issue.state == issueClosed && issue.column == a.Columns.done && !issue.closedAt.Before(since)
	})
}

func (a Adapter) now() time.Time {
	if a.Now == nil {
		return time.Now()
	}
	return a.Now()
}

// WithdrawnTickets returns the open issues that a person moved back to the
// planning or not-planned column.
func (a Adapter) WithdrawnTickets(ctx context.Context) ([]port.TicketRef, error) {
	return a.ticketsWhere(ctx, func(issue boardIssue) bool {
		return issue.state == issueOpen && (issue.column == a.Columns.planning || issue.column == a.Columns.notPlanned)
	})
}

// NotPlannedUnstartedTickets returns the issues closed as not planned whose
// card is in none of the done, not-planned, implementing, and in-review
// columns.
func (a Adapter) NotPlannedUnstartedTickets(ctx context.Context) ([]port.TicketRef, error) {
	return a.ticketsWhere(ctx, func(issue boardIssue) bool {
		return issue.state == issueClosedAsNotPlanned && !a.isFinished(issue.column) && !a.isStarted(issue.column)
	})
}

// NotPlannedStartedTickets returns the issues closed as not planned whose card
// is in the implementing or in-review column and that carry no failure label.
func (a Adapter) NotPlannedStartedTickets(ctx context.Context) ([]port.TicketRef, error) {
	return a.ticketsWhere(ctx, func(issue boardIssue) bool {
		return issue.state == issueClosedAsNotPlanned && a.isStarted(issue.column) && !a.isFailed(issue.labels)
	})
}

func (a Adapter) ClosedAsNotPlanned(ctx context.Context, ticket port.TicketRef) (bool, error) {
	issue := issueName(ticket)
	output, err := a.Runner.Output(ctx, command.Command{Name: "gh", Args: issueArgs(ticket, "view", "--json", "state,stateReason")})
	if err != nil {
		return false, fmt.Errorf("view issue %s: %w", issue, err)
	}
	var record struct {
		State       string `json:"state"`
		StateReason string `json:"stateReason"`
	}
	if err := json.Unmarshal([]byte(output), &record); err != nil {
		return false, fmt.Errorf("read issue %s: %w", issue, err)
	}
	state, err := newIssueState(record.State, record.StateReason)
	if err != nil {
		return false, fmt.Errorf("read issue %s: %w", issue, err)
	}
	return state == issueClosedAsNotPlanned, nil
}

func (a Adapter) ticketsWhere(ctx context.Context, matches func(boardIssue) bool) ([]port.TicketRef, error) {
	issues, err := a.boardIssues(ctx)
	if err != nil {
		return nil, err
	}
	var found []port.TicketRef
	for _, issue := range issues {
		if matches(issue) {
			found = append(found, issue.ticket)
		}
	}
	return found, nil
}

func (a Adapter) isStarted(column string) bool {
	return column == a.Columns.implementing || column == a.Columns.inReview
}

func (a Adapter) isFinished(column string) bool {
	return column == a.Columns.done || column == a.Columns.notPlanned
}

func (a Adapter) MarkQueued(ctx context.Context, ticket port.TicketRef) error {
	return a.moveCard(ctx, ticket, a.Columns.queued)
}

func (a Adapter) MarkImplementing(ctx context.Context, ticket port.TicketRef) error {
	return a.moveCard(ctx, ticket, a.Columns.implementing)
}

func (a Adapter) MarkInReview(ctx context.Context, ticket port.TicketRef) error {
	return a.moveCard(ctx, ticket, a.Columns.inReview)
}

func (a Adapter) MarkDone(ctx context.Context, ticket port.TicketRef) error {
	return a.moveCard(ctx, ticket, a.Columns.done)
}

func (a Adapter) MarkNotPlanned(ctx context.Context, ticket port.TicketRef) error {
	return a.moveCard(ctx, ticket, a.Columns.notPlanned)
}

func (a Adapter) ReportFailure(ctx context.Context, ticket port.TicketRef, message string) error {
	issue := issueName(ticket)
	read, err := a.readBoard(ctx)
	if err != nil {
		return err
	}
	item, found := read.item(ticket)
	if !found {
		return fmt.Errorf("report the failure of issue %s: the issue is not on project %s/%d", issue, a.Owner, a.ProjectNumber)
	}
	if _, err := a.Runner.Output(ctx, command.Command{Name: "gh", Args: issueArgs(ticket, "edit", "--add-label", a.FailureLabel)}); err != nil {
		return fmt.Errorf("label issue %s as %s: %w", issue, a.FailureLabel, err)
	}
	body := fmt.Sprintf("paracell factory stopped this ticket at %s.\n\n```\n%s\n```\n\n"+
		"Fix the issue and remove the `%s` label. The factory then tries again.",
		item.column(), message, a.FailureLabel)
	if _, err := a.Runner.Output(ctx, command.Command{Name: "gh", Args: issueArgs(ticket, "comment", "--body-file", "-"), Stdin: body}); err != nil {
		return fmt.Errorf("comment on issue %s: %w", issue, err)
	}
	return nil
}

// issueArgs returns the arguments of gh issue <verb> for the ticket's issue.
func issueArgs(ticket port.TicketRef, verb string, rest ...string) []string {
	return append([]string{"issue", verb, strconv.Itoa(ticket.Number), "--repo", ticket.Repository}, rest...)
}

func issueName(ticket port.TicketRef) string {
	return fmt.Sprintf("%s#%d", ticket.Repository, ticket.Number)
}

func (a Adapter) isFailed(labels []string) bool {
	return a.FailureLabel != "" && slices.Contains(labels, a.FailureLabel)
}

func (a Adapter) boardIssues(ctx context.Context) ([]boardIssue, error) {
	read, err := a.readBoard(ctx)
	if err != nil {
		return nil, err
	}
	issues := make([]boardIssue, 0, len(read.items))
	for _, item := range read.items {
		issue, err := item.issue()
		if err != nil {
			return nil, fmt.Errorf("read issue %s#%d on project %s/%d: %w", item.Content.Repository.NameWithOwner, item.Content.Number, a.Owner, a.ProjectNumber, err)
		}
		issues = append(issues, issue)
	}
	return issues, nil
}

func (a Adapter) moveCard(ctx context.Context, ticket port.TicketRef, column string) error {
	read, err := a.readBoard(ctx)
	if err != nil {
		return err
	}
	option, ok := read.options[column]
	if !ok {
		return fmt.Errorf("field %s of project %s/%d has no option %q", a.StatusField, a.Owner, a.ProjectNumber, column)
	}
	item, found := read.item(ticket)
	if !found {
		return fmt.Errorf("the issue %s (ticket %s) is not on project %s/%d", issueName(ticket), ticket.ID, a.Owner, a.ProjectNumber)
	}
	if item.column() == column {
		return nil
	}
	args := []string{"api", "graphql", "-f", "query=" + moveCardMutation, "-f", "project=" + read.projectID, "-f", "item=" + item.ID, "-f", "field=" + read.fieldID, "-f", "option=" + option}
	if _, err := a.Runner.Output(ctx, command.Command{Name: "gh", Args: args}); err != nil {
		return fmt.Errorf("update field %s of project %s/%d: %w", a.StatusField, a.Owner, a.ProjectNumber, err)
	}
	return nil
}

func (a Adapter) readBoard(ctx context.Context) (board, error) {
	read := board{options: map[string]string{}}
	cursor := ""
	for {
		page, err := a.readBoardPage(ctx, cursor)
		if err != nil {
			return board{}, err
		}
		project := page.Data.User.ProjectV2
		if project == nil {
			return board{}, fmt.Errorf("project %s/%d not found", a.Owner, a.ProjectNumber)
		}
		if project.Field == nil || project.Field.ID == "" {
			return board{}, fmt.Errorf("project %s/%d has no single select field %s", a.Owner, a.ProjectNumber, a.StatusField)
		}
		read.projectID = project.ID
		read.fieldID = project.Field.ID
		for _, option := range project.Field.Options {
			read.options[option.Name] = option.ID
		}
		for _, item := range project.Items.Nodes {
			if item.Content.Number != 0 {
				read.items = append(read.items, item)
			}
		}
		if !project.Items.PageInfo.HasNextPage {
			return read, nil
		}
		cursor = project.Items.PageInfo.EndCursor
	}
}

func (a Adapter) readBoardPage(ctx context.Context, cursor string) (boardResponse, error) {
	args := []string{"api", "graphql", "-f", "query=" + boardQuery, "-f", "owner=" + a.Owner, "-F", "number=" + strconv.Itoa(a.ProjectNumber), "-f", "field=" + a.StatusField}
	if cursor != "" {
		args = append(args, "-f", "cursor="+cursor)
	}
	output, err := a.Runner.Output(ctx, command.Command{Name: "gh", Args: args})
	if err != nil {
		return boardResponse{}, fmt.Errorf("read project %s/%d: %w", a.Owner, a.ProjectNumber, err)
	}
	var page boardResponse
	if err := json.Unmarshal([]byte(output), &page); err != nil {
		return boardResponse{}, fmt.Errorf("read project %s/%d: %w", a.Owner, a.ProjectNumber, err)
	}
	return page, nil
}

func (b board) item(ticket port.TicketRef) (boardItemRecord, bool) {
	for _, item := range b.items {
		if string(item.Content.DatabaseID) == ticket.ID {
			return item, true
		}
	}
	return boardItemRecord{}, false
}

func (r boardItemRecord) column() string {
	if r.Status == nil {
		return ""
	}
	return r.Status.Name
}

func (r boardItemRecord) issue() (boardIssue, error) {
	state, err := newIssueState(r.Content.State, r.Content.StateReason)
	if err != nil {
		return boardIssue{}, err
	}
	ticket, err := port.NewTicketRef(string(r.Content.DatabaseID), r.Content.Repository.NameWithOwner, r.Content.Number)
	if err != nil {
		return boardIssue{}, err
	}
	issue := boardIssue{
		ticket:    ticket,
		column:    r.column(),
		state:     state,
		labels:    labelNames(r.Content.Labels.Nodes),
		createdAt: r.Content.CreatedAt,
	}
	if r.Content.ClosedAt != nil {
		issue.closedAt = *r.Content.ClosedAt
	}
	return issue, nil
}

func labelNames(records []labelRecord) []string {
	names := make([]string, 0, len(records))
	for _, record := range records {
		names = append(names, record.Name)
	}
	return names
}
