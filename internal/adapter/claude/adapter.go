package claude

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"iter"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/hgsg11/paracell-factory/internal/adapter/command"
	"github.com/hgsg11/paracell-factory/internal/domain/port"
)

const resultPrefix = "RESULT:"

// sessionNamespace is the UUID namespace of the Claude session IDs. A ticket's
// session ID is the UUIDv5 of its ticket ID in this namespace, so the session
// follows from the ticket ID and the factory stores none.
var sessionNamespace = uuid.MustParse("6f1d2c1e-3b0a-4f43-9d55-6a2f0c7e8b14")

// SessionID returns the Claude session ID of the ticket.
func SessionID(ticket port.TicketRef) string {
	return uuid.NewSHA1(sessionNamespace, []byte(ticket.ID)).String()
}

type Runner interface {
	Output(ctx context.Context, command command.Command) (string, error)
}

// AgentLogs opens the log of the implementation agent. The output of the
// queue agent is not kept.
type AgentLogs interface {
	ImplementLog(ticketID string, attempt int32) (io.WriteCloser, error)
}

type Adapter struct {
	Runner      Runner
	Root        string
	Logs        AgentLogs
	Permissions Permissions
}

var streamArgs = []string{"--output-format", "stream-json", "--verbose"}

// PermissionModes are the values `claude --permission-mode` accepts.
var PermissionModes = []string{"acceptEdits", "auto", "bypassPermissions", "manual", "dontAsk", "plan"}

// Permissions says what the implementation agent may do without asking.
// `claude -p` has no one to ask, so an action that needs permission and is
// not allowed here does not run. An empty field passes nothing.
type Permissions struct {
	Mode            string
	AllowedTools    []string
	DisallowedTools []string
}

func permissionArgs(permissions Permissions) []string {
	var args []string
	if permissions.Mode != "" {
		args = append(args, "--permission-mode", permissions.Mode)
	}
	if len(permissions.AllowedTools) > 0 {
		args = append(append(args, "--allowedTools"), permissions.AllowedTools...)
	}
	if len(permissions.DisallowedTools) > 0 {
		args = append(append(args, "--disallowedTools"), permissions.DisallowedTools...)
	}
	return args
}

var _ port.AgentPort = Adapter{}

func (a Adapter) QueueTicket(ctx context.Context, request port.QueueRequest) (port.QueueReport, error) {
	name := ticketName(request.Ticket)
	args := append([]string{"-p", queuePrompt(request), "--allowedTools", queueAllowedTools(a.Root)}, streamArgs...)
	output, err := a.Runner.Output(ctx, command.Command{Dir: a.Root, Name: "claude", Args: args, UnsetEnv: []string{"PARACELL_CELL"}})
	if err != nil {
		return port.QueueReport{}, agentError("queue agent", name, lastMessage(output), err)
	}
	message, value, found := splitResultLine(resultText(output))
	if !found {
		return port.QueueReport{}, fmt.Errorf("queue agent for %s ended without a %q line", name, resultPrefix)
	}
	result, err := port.NewQueueResult(value)
	if err != nil {
		return port.QueueReport{}, fmt.Errorf("queue agent for %s: %w", name, err)
	}
	return port.QueueReport{Result: result, Message: message}, nil
}

// queuePrompt separates the issue, which the agent reads, from the paracell
// ticket ID, which it registers, and lists the running tickets so that the
// agent can match the ISSUE column of paracell planned to the issues a
// ticket refers to.
func queuePrompt(request port.QueueRequest) string {
	ticket := request.Ticket
	var prompt strings.Builder
	fmt.Fprintf(&prompt, "Queue the approved development ticket %s with the paracell-queue skill.\n\n", ticket.ID)
	fmt.Fprintf(&prompt, "The ticket is the GitHub issue %s. Read the issue with `gh issue view %d --repo %s`. "+
		"Use %s as the paracell ticket ID everywhere paracell needs it: in `paracell queue`, in the name of the declaration file `.paracell/plans/%s.paths`, and inside `--command`. "+
		"Do not use the issue number %d as the paracell ticket ID.\n\n",
		issueReference(ticket), ticket.Number, ticket.Repository, ticket.ID, ticket.ID, ticket.Number)
	prompt.WriteString("The tickets in progress, as paracell ticket ID and GitHub issue. The ISSUE column of `paracell planned` shows the paracell ticket ID; " +
		"use this table to match it to the issues this ticket depends on:\n")
	if len(request.Running) == 0 {
		prompt.WriteString("- (none)\n")
	}
	for _, running := range request.Running {
		fmt.Fprintf(&prompt, "- %s: %s\n", running.ID, issueReference(running))
	}
	return prompt.String()
}

func splitResultLine(output string) (string, string, bool) {
	trimmed := strings.TrimSpace(output)
	cut := strings.LastIndex(trimmed, "\n")
	last := strings.TrimSpace(trimmed[cut+1:])
	value, found := strings.CutPrefix(last, resultPrefix)
	if !found {
		return "", "", false
	}
	return strings.TrimSpace(trimmed[:max(cut, 0)]), strings.TrimSpace(value), true
}

func queueAllowedTools(root string) string {
	plans := "/" + filepath.Join(root, ".paracell", "plans") + "/**"
	return strings.Join([]string{
		"Skill", "Read", "Grep", "Glob",
		"Write(" + plans + ")", "Edit(" + plans + ")",
		"Bash(printenv PARACELL_CELL)", "Bash(printenv PARACELL_ROOT)",
		"Bash(gh issue view:*)", "Bash(gh issue comment:*)",
		"Bash(paracell planned:*)", "Bash(paracell queue:*)", "Bash(paracell ls:*)",
	}, " ")
}

func (a Adapter) Implement(ctx context.Context, request port.ImplementRequest) (port.ImplementReport, error) {
	ticket := request.Ticket
	attempt := max(request.Attempt, 1)
	agentLog, err := a.Logs.ImplementLog(ticket.ID, attempt)
	if err != nil {
		return port.ImplementReport{}, fmt.Errorf("implementation agent for %s: %w", ticketName(ticket), err)
	}
	defer agentLog.Close()
	session := []string{"--session-id", SessionID(ticket)}
	if attempt > 1 {
		session = []string{"--resume", SessionID(ticket)}
	}
	args := append(append([]string{"enter", ticket.ID, "--", "claude", "-p", implementPrompt(ticket)}, streamArgs...), session...)
	args = append(append(args, modelArgs(request.Model)...), permissionArgs(a.Permissions)...)
	output, err := a.Runner.Output(ctx, command.Command{Dir: a.Root, Name: "paracell", Args: args, Stdout: agentLog})
	last := lastMessage(output)
	if err != nil {
		return port.ImplementReport{}, agentError("implementation agent", ticketName(ticket), last, err)
	}
	return port.ImplementReport{Message: last}, nil
}

func agentError(agent string, name string, last string, err error) error {
	if last == "" {
		return fmt.Errorf("%s for %s ended without a last message: %w", agent, name, err)
	}
	return fmt.Errorf("%s for %s ended with the last message:\n%s\n\n%w", agent, name, last, err)
}

type streamEvent struct {
	Type    string `json:"type"`
	Result  string `json:"result"`
	Message struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"message"`
}

// lastMessage returns the text of the last result event, or the last text
// the assistant wrote when there is no result.
func lastMessage(output string) string {
	if result := resultText(output); result != "" {
		return result
	}
	var assistant string
	for event := range streamEvents(output) {
		if text := assistantText(event); event.Type == "assistant" && text != "" {
			assistant = text
		}
	}
	return strings.TrimSpace(assistant)
}

// resultText returns the text of the last result event.
func resultText(output string) string {
	var result string
	for event := range streamEvents(output) {
		if event.Type == "result" && event.Result != "" {
			result = event.Result
		}
	}
	return strings.TrimSpace(result)
}

func streamEvents(output string) iter.Seq[streamEvent] {
	return func(yield func(streamEvent) bool) {
		for line := range strings.Lines(output) {
			var event streamEvent
			if json.Unmarshal([]byte(line), &event) != nil {
				continue
			}
			if !yield(event) {
				return
			}
		}
	}
}

func assistantText(event streamEvent) string {
	var texts []string
	for _, content := range event.Message.Content {
		if content.Type == "text" && strings.TrimSpace(content.Text) != "" {
			texts = append(texts, content.Text)
		}
	}
	return strings.Join(texts, "\n")
}

// implementPrompt hands the implementation to ticket-to-pr-lite, which loops
// implementation, verification, and reviews until it commits, and keeps the
// push and the pull request with the agent.
func implementPrompt(ticket port.TicketRef) string {
	var prompt strings.Builder
	fmt.Fprintf(&prompt, "Implement development ticket %s with ticket-to-pr-lite and open a pull request for it.\n\n%s It is the single source of truth.\n\n", ticket.ID, issueSentence(ticket))
	fmt.Fprintf(&prompt, "You are in the paracell Cell of this ticket; do not check for it. "+
		"The repository to change is %s. Its worktree is the git worktree under the current directory (a directory that holds `.git`) whose `origin` is that repository, "+
		"and it is already on the ticket's branch.\n\n", ticket.Repository)
	prompt.WriteString("1. Move to the worktree with a Bash call that runs only `cd <worktree>`.\n" +
		"2. If the worktree has no `.claude/ticket-to-pr/` directory, change nothing, do not push, do not open a pull request, and stop. " +
		"Say in your last message that the repository has no `.claude/ticket-to-pr/`, so ticket-to-pr-lite cannot implement the ticket.\n")
	fmt.Fprintf(&prompt, "3. In the worktree, run `/ticket-to-pr-lite:ticket-to-pr %s` and let it implement, verify, and review the ticket until it commits. "+
		"If it stops without committing, do not push, do not open a pull request, and stop. Say in your last message which checks or findings remain.\n", issueURL(ticket))
	prompt.WriteString("4. After it commits, read the pull request base from the branch's upstream with `git rev-parse --abbrev-ref @{upstream}` " +
		"(for example `origin/main` means the base `main`), unless the repository rules name another base.\n" +
		"5. Push the checked-out branch with `git push -u origin HEAD`.\n")
	prompt.WriteString("6. Check each acceptance criterion of the issue against what was committed and verified. " +
		"A criterion is unmet when its change is missing, for example because a file could not be edited, or when a check it needs could not run.\n")
	fmt.Fprintf(&prompt, "7. Open the pull request with `gh pr create --repo %s --base <base> --head <branch>`, and add `--draft` when any acceptance criterion is unmet. "+
		"Write a reference to the issue, %s, in the body of the pull request, and list each unmet acceptance criterion with the reason in the body. "+
		"If a pull request for the branch already exists, push to it instead of opening another, and when any acceptance criterion is unmet, turn it back into a draft with `gh pr ready --undo`.", ticket.Repository, issueReference(ticket))
	return prompt.String()
}

func issueURL(ticket port.TicketRef) string {
	return fmt.Sprintf("https://github.com/%s/issues/%d", ticket.Repository, ticket.Number)
}

// issueSentence tells the agent that the paracell ticket ID is not the issue
// number and how to read the issue.
func issueSentence(ticket port.TicketRef) string {
	return fmt.Sprintf("The ticket is the GitHub issue %s; read it with `gh issue view %d --repo %s`. %s is its paracell ticket ID, not an issue number.",
		issueReference(ticket), ticket.Number, ticket.Repository, ticket.ID)
}

func issueReference(ticket port.TicketRef) string {
	return fmt.Sprintf("%s#%d", ticket.Repository, ticket.Number)
}

func ticketName(ticket port.TicketRef) string {
	return fmt.Sprintf("issue %s (ticket %s)", issueReference(ticket), ticket.ID)
}

func modelArgs(model string) []string {
	if model == "" {
		return nil
	}
	return []string{"--model", model}
}
