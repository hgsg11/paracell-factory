package githubproject

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hgsg11/paracell-factory/internal/adapter/command"
	"github.com/hgsg11/paracell-factory/internal/domain/port"
)

const (
	firstBoardPage = `{"data":{"user":{"projectV2":{"id":"P1","field":{"id":"F1","options":[{"id":"o-ready","name":"実装待ち"},{"id":"o-queued","name":"キュー済み"},{"id":"o-implementing","name":"実装中"},{"id":"o-review","name":"PRレビュー中"},{"id":"o-done","name":"Done"},{"id":"o-not-planned","name":"実装対象外"}]},
"items":{"pageInfo":{"hasNextPage":true,"endCursor":"c1"},"nodes":[
{"id":"I5","fieldValueByName":{"name":"実装待ち"},"content":{"fullDatabaseId":"1005","number":5,"createdAt":"2026-12-01T00:00:00Z","state":"OPEN","stateReason":null,"repository":{"nameWithOwner":"o/r"},"labels":{"nodes":[]}}},
{"id":"I9","fieldValueByName":{"name":"実装待ち"},"content":{"fullDatabaseId":"2009","number":9,"createdAt":"2026-12-01T00:00:00Z","state":"OPEN","repository":{"nameWithOwner":"o/other"},"labels":{"nodes":[]}}},
{"id":"D1","fieldValueByName":{"name":"実装待ち"},"content":{}}]}}}}}`
	secondBoardPage = `{"data":{"user":{"projectV2":{"id":"P1","field":{"id":"F1","options":[{"id":"o-ready","name":"実装待ち"},{"id":"o-queued","name":"キュー済み"}]},
"items":{"pageInfo":{"hasNextPage":false,"endCursor":"c2"},"nodes":[
{"id":"I6","fieldValueByName":null,"content":{"fullDatabaseId":"1006","number":6,"createdAt":"2026-12-02T00:00:00Z","state":"CLOSED","stateReason":"NOT_PLANNED","repository":{"nameWithOwner":"o/r"},"labels":{"nodes":[]}}}]}}}}}`
)

type fakeRunner struct {
	outputs  []string
	err      error
	callErrs map[int]error
	commands []command.Command
}

func (r *fakeRunner) Output(_ context.Context, cmd command.Command) (string, error) {
	r.commands = append(r.commands, cmd)
	if r.err != nil {
		return "", r.err
	}
	if err := r.callErrs[len(r.commands)]; err != nil {
		return "", err
	}
	output := r.outputs[0]
	r.outputs = r.outputs[1:]
	return output, nil
}

type card struct {
	number    int
	id        string
	repo      string
	column    string
	state     string
	reason    string
	labels    []string
	createdAt time.Time
	closedAt  time.Time
}

func boardPage(t *testing.T, cards ...card) string {
	t.Helper()
	nodes := []map[string]any{}
	for _, c := range cards {
		labels := []map[string]string{}
		for _, label := range c.labels {
			labels = append(labels, map[string]string{"name": label})
		}
		var status any
		if c.column != "" {
			status = map[string]string{"name": c.column}
		}
		id, repo := c.id, c.repo
		if id == "" {
			id = idOf(c.number)
		}
		if repo == "" {
			repo = "o/r"
		}
		var closedAt any
		if !c.closedAt.IsZero() {
			closedAt = c.closedAt.Format(time.RFC3339)
		}
		nodes = append(nodes, map[string]any{
			"id":               "item-" + strconv.Itoa(c.number),
			"fieldValueByName": status,
			"content": map[string]any{
				"fullDatabaseId": id,
				"number":         c.number,
				"createdAt":      c.createdAt.Format(time.RFC3339),
				"closedAt":       closedAt,
				"state":          c.state,
				"stateReason":    c.reason,
				"repository":     map[string]string{"nameWithOwner": repo},
				"labels":         map[string]any{"nodes": labels},
			},
		})
	}
	page := map[string]any{"data": map[string]any{"user": map[string]any{"projectV2": map[string]any{
		"id":    "P1",
		"field": map[string]any{"id": "F1", "options": []map[string]string{{"id": "o-queued", "name": "キュー済み"}}},
		"items": map[string]any{"pageInfo": map[string]any{"hasNextPage": false}, "nodes": nodes},
	}}}}
	encoded, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func openIssue(number int, column string) card {
	return card{number: number, column: column, state: "OPEN"}
}

func closedAsNotPlanned(number int, column string) card {
	return card{number: number, column: column, state: "CLOSED", reason: "NOT_PLANNED"}
}

func testColumns(t *testing.T) Columns {
	t.Helper()
	columns, err := NewColumns("計画中", "実装待ち", "キュー済み", "実装中", "PRレビュー中", "Done", "実装対象外")
	if err != nil {
		t.Fatal(err)
	}
	return columns
}

func newAdapter(t *testing.T, runner Runner) Adapter {
	t.Helper()
	return Adapter{Runner: runner, Owner: "hgsg11", ProjectNumber: 1, StatusField: "Status", Columns: testColumns(t), FailureLabel: "要対応"}
}

// idOf returns the fullDatabaseId of issue o/r#number in these tests. It
// differs from the number so that a test sees which one the adapter uses.
func idOf(number int) string {
	return strconv.Itoa(1000 + number)
}

func ticketOf(number int) port.TicketRef {
	return port.TicketRef{ID: idOf(number), Repository: "o/r", Number: number}
}

func numbers(tickets []port.TicketRef) []string {
	numbers := make([]string, 0, len(tickets))
	for _, ticket := range tickets {
		numbers = append(numbers, strconv.Itoa(ticket.Number))
	}
	return numbers
}

func argValue(cmd command.Command, name string) string {
	for i, arg := range cmd.Args {
		if (arg == "-f" || arg == "-F") && i+1 < len(cmd.Args) && strings.HasPrefix(cmd.Args[i+1], name+"=") {
			return strings.TrimPrefix(cmd.Args[i+1], name+"=")
		}
	}
	return ""
}

func commandArgs(commands []command.Command) []string {
	var args []string
	for _, cmd := range commands {
		args = append(args, strings.Join(cmd.Args, " "))
	}
	return args
}

func TestReadyTickets_AC5_実装待ちで要対応のないopenのissueを古い順に返す(t *testing.T) {
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	third := openIssue(3, "実装待ち")
	third.createdAt = base.Add(2 * time.Hour)
	first := openIssue(1, "実装待ち")
	first.createdAt = base
	labeled := openIssue(2, "実装待ち")
	labeled.createdAt = base.Add(time.Hour)
	labeled.labels = []string{"要対応"}
	closed := card{number: 6, column: "実装待ち", state: "CLOSED", createdAt: base}
	runner := &fakeRunner{outputs: []string{boardPage(t, third, first, labeled, openIssue(4, "キュー済み"), openIssue(5, "計画中"), closed)}}

	got, err := newAdapter(t, runner).ReadyTickets(context.Background())

	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"1", "3"}; !slices.Equal(numbers(got), want) {
		t.Fatalf("ReadyTickets = %v, want %v", got, want)
	}
}

func TestReadyTickets_AC5_失敗ラベルが空なら空のラベルを要対応とみなさない(t *testing.T) {
	ready := openIssue(1, "実装待ち")
	ready.labels = []string{""}
	adapter := newAdapter(t, &fakeRunner{outputs: []string{boardPage(t, ready)}})
	adapter.FailureLabel = ""

	got, err := adapter.ReadyTickets(context.Background())

	if err != nil || !slices.Equal(numbers(got), []string{"1"}) {
		t.Fatalf("ReadyTickets = %v, %v; want [1]", got, err)
	}
}

func TestWithdrawnTickets_AC9_計画中か実装対象外に戻されたopenのissueを返す(t *testing.T) {
	runner := &fakeRunner{outputs: []string{boardPage(t,
		openIssue(1, "計画中"),
		openIssue(2, "実装対象外"),
		openIssue(3, "実装待ち"),
		openIssue(4, "キュー済み"),
		closedAsNotPlanned(5, "計画中"),
		closedAsNotPlanned(6, "実装対象外"),
	)}}

	got, err := newAdapter(t, runner).WithdrawnTickets(context.Background())

	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"1", "2"}; !slices.Equal(numbers(got), want) {
		t.Fatalf("WithdrawnTickets = %v, want %v", got, want)
	}
}

func TestQueuedTickets_AC9_キュー済みのopenのissueをボードの順で返す(t *testing.T) {
	runner := &fakeRunner{outputs: []string{boardPage(t,
		openIssue(7, "キュー済み"),
		openIssue(2, "キュー済み"),
		closedAsNotPlanned(3, "キュー済み"),
		openIssue(4, "実装中"),
		openIssue(5, "PRレビュー中"),
		openIssue(6, "計画中"),
	)}}

	got, err := newAdapter(t, runner).QueuedTickets(context.Background())

	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"7", "2"}; !slices.Equal(numbers(got), want) {
		t.Fatalf("QueuedTickets = %v, want %v", got, want)
	}
}

func TestImplementingTickets_AC9_実装中のカードをissueの状態に関わらずすべて返す(t *testing.T) {
	runner := &fakeRunner{outputs: []string{boardPage(t,
		openIssue(1, "実装中"),
		openIssue(2, "PRレビュー中"),
		closedAsNotPlanned(3, "実装中"),
		openIssue(4, "キュー済み"),
		openIssue(5, "Done"),
	)}}

	got, err := newAdapter(t, runner).ImplementingTickets(context.Background())

	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"1", "3"}; !slices.Equal(numbers(got), want) {
		t.Fatalf("ImplementingTickets = %v, want %v", got, want)
	}
}

func TestInReviewTickets_AC9_PRレビュー中のカードをnot_plannedで閉じたissueを除いて返す(t *testing.T) {
	runner := &fakeRunner{outputs: []string{boardPage(t,
		openIssue(1, "PRレビュー中"),
		card{number: 2, column: "PRレビュー中", state: "CLOSED", reason: "COMPLETED"},
		closedAsNotPlanned(3, "PRレビュー中"),
		openIssue(4, "実装中"),
	)}}

	got, err := newAdapter(t, runner).InReviewTickets(context.Background())

	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"1", "2"}; !slices.Equal(numbers(got), want) {
		t.Fatalf("InReviewTickets = %v, want %v", got, want)
	}
}

func TestMergedTickets_Doneの列で完了で閉じてから1日以内のissueだけを返す(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	closed := func(number int, column string, reason string, closedAt time.Time) card {
		return card{number: number, column: column, state: "CLOSED", reason: reason, closedAt: closedAt}
	}
	notPlanned := closed(5, "Done", "NOT_PLANNED", now.Add(-time.Hour))
	runner := &fakeRunner{outputs: []string{boardPage(t,
		closed(1, "Done", "COMPLETED", now.Add(-time.Hour)),
		closed(2, "Done", "", now.Add(-24*time.Hour)),
		closed(3, "Done", "COMPLETED", now.Add(-24*time.Hour-time.Second)),
		openIssue(4, "Done"),
		notPlanned,
		closed(6, "PRレビュー中", "COMPLETED", now.Add(-time.Hour)),
		closed(7, "Done", "DUPLICATE", now.Add(-time.Minute)),
		card{number: 8, column: "Done", state: "CLOSED", reason: "COMPLETED"},
	)}}
	adapter := newAdapter(t, runner)
	adapter.Now = func() time.Time { return now }

	got, err := adapter.MergedTickets(context.Background())

	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"1", "2", "7"}; !slices.Equal(numbers(got), want) {
		t.Fatalf("MergedTickets = %v, want %v", got, want)
	}
	if !strings.Contains(argValue(runner.commands[0], "query"), "closedAt") {
		t.Fatalf("query = %s, want closedAt", argValue(runner.commands[0], "query"))
	}
}

func TestMergedTickets_Nowがなければ今の時刻で決める(t *testing.T) {
	recent := card{number: 1, column: "Done", state: "CLOSED", reason: "COMPLETED", closedAt: time.Now().Add(-time.Hour)}
	old := card{number: 2, column: "Done", state: "CLOSED", reason: "COMPLETED", closedAt: time.Now().Add(-48 * time.Hour)}

	got, err := newAdapter(t, &fakeRunner{outputs: []string{boardPage(t, recent, old)}}).MergedTickets(context.Background())

	if err != nil || !slices.Equal(numbers(got), []string{"1"}) {
		t.Fatalf("MergedTickets = %v, %v; want [1]", got, err)
	}
}

func TestBoardQueries_AC9_ボードが読めなければエラーを返す(t *testing.T) {
	failure := errors.New("gh: rate limited")
	adapter := newAdapter(t, &fakeRunner{err: failure})

	for name, query := range map[string]func(context.Context) ([]port.TicketRef, error){
		"ReadyTickets":               adapter.ReadyTickets,
		"QueuedTickets":              adapter.QueuedTickets,
		"ImplementingTickets":        adapter.ImplementingTickets,
		"InReviewTickets":            adapter.InReviewTickets,
		"MergedTickets":              adapter.MergedTickets,
		"WithdrawnTickets":           adapter.WithdrawnTickets,
		"NotPlannedUnstartedTickets": adapter.NotPlannedUnstartedTickets,
		"NotPlannedStartedTickets":   adapter.NotPlannedStartedTickets,
	} {
		if _, err := query(context.Background()); !errors.Is(err, failure) {
			t.Errorf("%s error = %v, want the board error", name, err)
		}
	}
}

func TestNotPlannedStartedTickets_AC5_not_plannedで閉じた実装中かPRレビュー中のissueを要対応を除いて返す(t *testing.T) {
	labeled := closedAsNotPlanned(2, "実装中")
	labeled.labels = []string{"要対応"}
	runner := &fakeRunner{outputs: []string{boardPage(t,
		closedAsNotPlanned(1, "実装中"),
		labeled,
		card{number: 3, column: "PRレビュー中", state: "CLOSED", reason: "COMPLETED"},
		closedAsNotPlanned(4, "キュー済み"),
		closedAsNotPlanned(5, "実装対象外"),
		closedAsNotPlanned(6, "PRレビュー中"),
		openIssue(7, "実装中"),
	)}}

	got, err := newAdapter(t, runner).NotPlannedStartedTickets(context.Background())

	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"1", "6"}; !slices.Equal(numbers(got), want) {
		t.Fatalf("NotPlannedStartedTickets = %v, want %v", got, want)
	}
}

func TestNotPlannedUnstartedTickets_AC5_not_plannedで閉じた開始前のissueを終わった列を除いて返す(t *testing.T) {
	labeled := closedAsNotPlanned(8, "キュー済み")
	labeled.labels = []string{"要対応"}
	runner := &fakeRunner{outputs: []string{boardPage(t,
		closedAsNotPlanned(1, "計画中"),
		closedAsNotPlanned(2, "実装待ち"),
		closedAsNotPlanned(3, "実装対象外"),
		closedAsNotPlanned(4, "Done"),
		card{number: 5, column: "実装待ち", state: "CLOSED"},
		closedAsNotPlanned(6, "キュー済み"),
		closedAsNotPlanned(7, ""),
		labeled,
		closedAsNotPlanned(9, "実装中"),
		closedAsNotPlanned(10, "PRレビュー中"),
	)}}

	got, err := newAdapter(t, runner).NotPlannedUnstartedTickets(context.Background())

	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"1", "2", "6", "7", "8"}; !slices.Equal(numbers(got), want) {
		t.Fatalf("NotPlannedUnstartedTickets = %v, want %v", got, want)
	}
}

func TestReadyTickets_AC5_ボードの全ページからすべてのリポジトリのissueを読みfullDatabaseIdをIDにする(t *testing.T) {
	runner := &fakeRunner{outputs: []string{firstBoardPage, secondBoardPage}}

	got, err := newAdapter(t, runner).ReadyTickets(context.Background())

	if err != nil {
		t.Fatal(err)
	}
	want := []port.TicketRef{{ID: "1005", Repository: "o/r", Number: 5}, {ID: "2009", Repository: "o/other", Number: 9}}
	if !slices.Equal(got, want) {
		t.Fatalf("ReadyTickets = %+v, want %+v", got, want)
	}
	first, second := runner.commands[0], runner.commands[1]
	if first.Name != "gh" || first.Args[0] != "api" || first.Args[1] != "graphql" || argValue(first, "owner") != "hgsg11" || argValue(first, "number") != "1" || argValue(first, "field") != "Status" || argValue(first, "cursor") != "" {
		t.Fatalf("first page command = %+v", first)
	}
	if argValue(second, "cursor") != "c1" {
		t.Fatalf("second page cursor = %q, want c1", argValue(second, "cursor"))
	}
}

func TestReadyTickets_AC5_ボードが読めなければボード付きのエラーにする(t *testing.T) {
	failure := errors.New("gh: missing the project scope")
	cases := map[string]struct {
		runner  *fakeRunner
		message string
	}{
		"ボードがない":         {&fakeRunner{outputs: []string{`{"data":{"user":{"projectV2":null}}}`}}, "project hgsg11/1 not found"},
		"Statusフィールドがない": {&fakeRunner{outputs: []string{`{"data":{"user":{"projectV2":{"id":"P1","field":null,"items":{"nodes":[]}}}}}`}}, "no single select field Status"},
		"ghの失敗":          {&fakeRunner{err: failure}, "hgsg11/1"},
		"JSONでない出力":      {&fakeRunner{outputs: []string{"not json"}}, "hgsg11/1"},
		"未知のissueの状態":    {&fakeRunner{outputs: []string{boardPage(t, card{number: 5, column: "実装待ち", state: "LOCKED"})}}, "read issue o/r#5"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := newAdapter(t, tc.runner).ReadyTickets(context.Background())

			if err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("error = %v, want it to mention %q", err, tc.message)
			}
		})
	}
	if _, err := newAdapter(t, &fakeRunner{err: failure}).ReadyTickets(context.Background()); !errors.Is(err, failure) {
		t.Fatalf("error = %v, want the gh error", err)
	}
}

func TestNewIssueState_AC5_GitHubの状態と理由を読み未知の値を拒否する(t *testing.T) {
	cases := []struct {
		state  string
		reason string
		want   issueState
	}{
		{"OPEN", "", issueOpen},
		{"OPEN", "REOPENED", issueOpen},
		{"CLOSED", "NOT_PLANNED", issueClosedAsNotPlanned},
		{"CLOSED", "COMPLETED", issueClosed},
		{"CLOSED", "DUPLICATE", issueClosed},
		{"CLOSED", "", issueClosed},
	}
	for _, c := range cases {
		if got, err := newIssueState(c.state, c.reason); err != nil || got != c.want {
			t.Errorf("newIssueState(%q, %q) = %q, %v, want %q", c.state, c.reason, got, err, c.want)
		}
	}
	for _, rejected := range [][2]string{{"", ""}, {"LOCKED", ""}, {"CLOSED", "SPAM"}} {
		if _, err := newIssueState(rejected[0], rejected[1]); err == nil {
			t.Errorf("newIssueState(%q, %q) accepted an unknown value", rejected[0], rejected[1])
		}
	}
}

func TestMark_AC5_各命令はカードのStatusを対応する列にする(t *testing.T) {
	cases := []struct {
		name   string
		mark   func(Adapter) error
		option string
	}{
		{"MarkQueued", func(a Adapter) error { return a.MarkQueued(context.Background(), ticketOf(5)) }, "o-queued"},
		{"MarkImplementing", func(a Adapter) error { return a.MarkImplementing(context.Background(), ticketOf(5)) }, "o-implementing"},
		{"MarkInReview", func(a Adapter) error { return a.MarkInReview(context.Background(), ticketOf(5)) }, "o-review"},
		{"MarkDone", func(a Adapter) error { return a.MarkDone(context.Background(), ticketOf(5)) }, "o-done"},
		{"MarkNotPlanned", func(a Adapter) error { return a.MarkNotPlanned(context.Background(), ticketOf(5)) }, "o-not-planned"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runner := &fakeRunner{outputs: []string{firstBoardPage, secondBoardPage, ""}}

			err := tc.mark(newAdapter(t, runner))

			if err != nil {
				t.Fatal(err)
			}
			if len(runner.commands) != 3 {
				t.Fatalf("commands = %d, want two reads and one update", len(runner.commands))
			}
			update := runner.commands[2]
			if !strings.Contains(argValue(update, "query"), "updateProjectV2ItemFieldValue") || argValue(update, "project") != "P1" || argValue(update, "item") != "I5" || argValue(update, "field") != "F1" || argValue(update, "option") != tc.option {
				t.Fatalf("update command = %+v", update.Args)
			}
		})
	}
}

func TestMark_AC5_すでにその列なら書かない(t *testing.T) {
	runner := &fakeRunner{outputs: []string{boardPage(t, openIssue(5, "キュー済み"))}}

	err := newAdapter(t, runner).MarkQueued(context.Background(), ticketOf(5))

	if err != nil || len(runner.commands) != 1 {
		t.Fatalf("MarkQueued = %v after %d commands, want no update", err, len(runner.commands))
	}
}

func TestMark_AC5_選択肢かカードがなければエラーにする(t *testing.T) {
	cases := map[string]struct {
		pages   []string
		ticket  port.TicketRef
		mark    func(Adapter, port.TicketRef) error
		message string
	}{
		"選択肢がない": {[]string{boardPage(t, openIssue(5, "実装待ち"))}, ticketOf(5),
			func(a Adapter, ticket port.TicketRef) error { return a.MarkImplementing(context.Background(), ticket) }, `no option "実装中"`},
		"カードがない": {[]string{boardPage(t, openIssue(5, "実装待ち"))}, ticketOf(7),
			func(a Adapter, ticket port.TicketRef) error { return a.MarkQueued(context.Background(), ticket) }, "is not on project hgsg11/1"},
		"番号が同じで別のID": {[]string{firstBoardPage, secondBoardPage}, port.TicketRef{ID: "3005", Repository: "o/r", Number: 5},
			func(a Adapter, ticket port.TicketRef) error { return a.MarkQueued(context.Background(), ticket) }, "is not on project hgsg11/1"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			runner := &fakeRunner{outputs: tc.pages}

			err := tc.mark(newAdapter(t, runner), tc.ticket)

			if err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("error = %v, want it to mention %q", err, tc.message)
			}
		})
	}
}

func TestMark_AC5_更新の失敗を返す(t *testing.T) {
	failure := errors.New("gh: forbidden")
	runner := &fakeRunner{outputs: []string{firstBoardPage, secondBoardPage}, callErrs: map[int]error{3: failure}}

	err := newAdapter(t, runner).MarkQueued(context.Background(), ticketOf(5))

	if !errors.Is(err, failure) || !strings.Contains(err.Error(), "update field Status of project hgsg11/1") {
		t.Fatalf("error = %v, want the update error", err)
	}
}

func TestClosedAsNotPlanned_AC5_issueがnot_plannedで閉じられているかを答える(t *testing.T) {
	cases := map[string]struct {
		output string
		want   bool
	}{
		"not plannedで閉じた": {`{"state":"CLOSED","stateReason":"NOT_PLANNED"}`, true},
		"完了で閉じた":          {`{"state":"CLOSED","stateReason":"COMPLETED"}`, false},
		"open":            {`{"state":"OPEN","stateReason":""}`, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			runner := &fakeRunner{outputs: []string{tc.output}}

			got, err := newAdapter(t, runner).ClosedAsNotPlanned(context.Background(), ticketOf(5))

			if err != nil || got != tc.want {
				t.Fatalf("ClosedAsNotPlanned = %v, %v; want %v", got, err, tc.want)
			}
			if got := strings.Join(runner.commands[0].Args, " "); got != "issue view 5 --repo o/r --json state,stateReason" {
				t.Fatalf("args = %q", got)
			}
		})
	}
}

func TestClosedAsNotPlanned_AC5_ghの失敗と不正なJSONと未知の状態をエラーにする(t *testing.T) {
	failure := errors.New("gh: not logged in")
	if _, err := newAdapter(t, &fakeRunner{err: failure}).ClosedAsNotPlanned(context.Background(), ticketOf(5)); !errors.Is(err, failure) {
		t.Fatalf("error = %v, want the gh error", err)
	}
	for _, output := range []string{"not json", `{"state":"LOCKED"}`} {
		if _, err := newAdapter(t, &fakeRunner{outputs: []string{output}}).ClosedAsNotPlanned(context.Background(), ticketOf(5)); err == nil || !strings.Contains(err.Error(), "o/r#5") {
			t.Errorf("ClosedAsNotPlanned with %s = %v, want an error naming o/r#5", output, err)
		}
	}
}

func TestReportFailure_AC5_要対応ラベルを付けてからカードの列と理由と人がすることをコメントする(t *testing.T) {
	runner := &fakeRunner{outputs: []string{firstBoardPage, secondBoardPage, "", ""}}

	err := newAdapter(t, runner).ReportFailure(context.Background(), ticketOf(5), "no target names internal/x")

	if err != nil {
		t.Fatal(err)
	}
	if got := commandArgs(runner.commands[2:]); len(got) != 2 || got[0] != "issue edit 5 --repo o/r --add-label 要対応" || got[1] != "issue comment 5 --repo o/r --body-file -" {
		t.Fatalf("commands = %q", got)
	}
	body := runner.commands[3].Stdin
	for _, part := range []string{"at 実装待ち", "no target names internal/x", "remove the `要対応` label"} {
		if !strings.Contains(body, part) {
			t.Errorf("comment does not contain %q:\n%s", part, body)
		}
	}
	if strings.Contains(body, "<!--") || !strings.HasPrefix(body, "paracell factory stopped this ticket") {
		t.Fatalf("comment carries a marker:\n%s", body)
	}
}

func TestReportFailure_AC5_カードがなければラベルもコメントも付けずにエラーを返す(t *testing.T) {
	runner := &fakeRunner{outputs: []string{firstBoardPage, secondBoardPage}}

	err := newAdapter(t, runner).ReportFailure(context.Background(), ticketOf(7), "rejected")

	if err == nil || !strings.Contains(err.Error(), "is not on project hgsg11/1") || len(runner.commands) != 2 {
		t.Fatalf("error = %v after %d commands, want no label and no comment", err, len(runner.commands))
	}
}

func TestReportFailure_AC5_ラベルに失敗したらコメントせずにエラーを返す(t *testing.T) {
	failure := errors.New("gh: label not found")
	runner := &fakeRunner{outputs: []string{firstBoardPage, secondBoardPage}, callErrs: map[int]error{3: failure}}

	err := newAdapter(t, runner).ReportFailure(context.Background(), ticketOf(5), "rejected")

	if !errors.Is(err, failure) || !strings.Contains(err.Error(), "要対応") || len(runner.commands) != 3 {
		t.Fatalf("error = %v after %d commands, want only the failed label", err, len(runner.commands))
	}
}

func TestReportFailure_AC5_コメントの失敗を返す(t *testing.T) {
	failure := errors.New("gh: not logged in")
	runner := &fakeRunner{outputs: []string{firstBoardPage, secondBoardPage, ""}, callErrs: map[int]error{4: failure}}

	err := newAdapter(t, runner).ReportFailure(context.Background(), ticketOf(5), "rejected")

	if !errors.Is(err, failure) || !strings.Contains(err.Error(), "comment on issue o/r#5") {
		t.Fatalf("error = %v, want the comment error", err)
	}
}

func TestNewColumns_AC5_空の名前と重複した名前を拒否する(t *testing.T) {
	if _, err := NewColumns("計画中", " ", "キュー済み", "実装中", "PRレビュー中", "Done", "実装対象外"); err == nil {
		t.Fatal("NewColumns accepted an empty name")
	}
	if _, err := NewColumns("計画中", "実装待ち", "実装待ち", "実装中", "PRレビュー中", "Done", "実装対象外"); err == nil {
		t.Fatal("NewColumns accepted the same name for two stages")
	}
}

func TestNewColumns_AC5_前後の空白を除いて各段階の列を持つ(t *testing.T) {
	columns, err := NewColumns(" 計画中", "実装待ち ", "キュー済み", "実装中", "PRレビュー中", "Done", "実装対象外")

	if err != nil {
		t.Fatal(err)
	}
	want := Columns{planning: "計画中", ready: "実装待ち", queued: "キュー済み", implementing: "実装中", inReview: "PRレビュー中", done: "Done", notPlanned: "実装対象外"}
	if columns != want {
		t.Fatalf("columns = %+v, want %+v", columns, want)
	}
}

func TestReadyTickets_AC5_2つのリポジトリの同じ番号のissueを別のIDのチケットとして返す(t *testing.T) {
	app := card{number: 7, id: "3001", repo: "o/app", column: "実装待ち", state: "OPEN"}
	web := card{number: 7, id: "4001", repo: "o/web", column: "実装待ち", state: "OPEN"}
	adapter := newAdapter(t, &fakeRunner{outputs: []string{boardPage(t, app, web)}})

	got, err := adapter.ReadyTickets(context.Background())

	if err != nil {
		t.Fatal(err)
	}
	want := []port.TicketRef{{ID: "3001", Repository: "o/app", Number: 7}, {ID: "4001", Repository: "o/web", Number: 7}}
	if !slices.Equal(got, want) {
		t.Fatalf("ReadyTickets = %+v, want %+v", got, want)
	}
}

func TestReadyTickets_AC5_ボードのqueryでissueのfullDatabaseIdを読む(t *testing.T) {
	runner := &fakeRunner{outputs: []string{boardPage(t)}}

	if _, err := newAdapter(t, runner).ReadyTickets(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(argValue(runner.commands[0], "query"), "fullDatabaseId") {
		t.Fatalf("query = %s, want fullDatabaseId", argValue(runner.commands[0], "query"))
	}
}

func TestReadyTickets_AC5_fullDatabaseIdは数のJSONでも読みなければエラーにする(t *testing.T) {
	page := func(id string) string {
		return `{"data":{"user":{"projectV2":{"id":"P1","field":{"id":"F1","options":[]},"items":{"pageInfo":{"hasNextPage":false},"nodes":[
{"id":"I5","fieldValueByName":{"name":"実装待ち"},"content":{` + id + `"number":5,"createdAt":"2026-12-01T00:00:00Z","state":"OPEN","repository":{"nameWithOwner":"o/r"},"labels":{"nodes":[]}}}]}}}}}`
	}

	got, err := newAdapter(t, &fakeRunner{outputs: []string{page(`"fullDatabaseId":3912345678,`)}}).ReadyTickets(context.Background())
	if err != nil || len(got) != 1 || got[0].ID != "3912345678" {
		t.Fatalf("ReadyTickets = %+v, %v; want ID 3912345678", got, err)
	}
	for _, id := range []string{``, `"fullDatabaseId":null,`} {
		if _, err := newAdapter(t, &fakeRunner{outputs: []string{page(id)}}).ReadyTickets(context.Background()); err == nil || !strings.Contains(err.Error(), "o/r#5") {
			t.Errorf("ReadyTickets with %q = %v, want an error naming o/r#5", id, err)
		}
	}
}

func TestIssueCommands_AC5_ghのissueコマンドはチケットのリポジトリと番号を使う(t *testing.T) {
	other := port.TicketRef{ID: "2009", Repository: "o/other", Number: 9}
	runner := &fakeRunner{outputs: []string{`{"state":"OPEN"}`, firstBoardPage, secondBoardPage, "", ""}}
	adapter := newAdapter(t, runner)

	if _, err := adapter.ClosedAsNotPlanned(context.Background(), other); err != nil {
		t.Fatal(err)
	}
	if err := adapter.ReportFailure(context.Background(), other, "rejected"); err != nil {
		t.Fatal(err)
	}

	got := commandArgs(slices.Concat(runner.commands[:1], runner.commands[3:]))
	want := []string{"issue view 9 --repo o/other --json state,stateReason", "issue edit 9 --repo o/other --add-label 要対応", "issue comment 9 --repo o/other --body-file -"}
	if !slices.Equal(got, want) {
		t.Fatalf("commands = %q, want %q", got, want)
	}
}

func TestMark_AC5_カードはチケットのIDで探す(t *testing.T) {
	runner := &fakeRunner{outputs: []string{firstBoardPage, secondBoardPage, ""}}

	err := newAdapter(t, runner).MarkQueued(context.Background(), port.TicketRef{ID: "2009", Repository: "o/other", Number: 9})

	if err != nil {
		t.Fatal(err)
	}
	if got := argValue(runner.commands[2], "item"); got != "I9" {
		t.Fatalf("updated item = %q, want I9", got)
	}
}
