package claude

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/hgsg11/paracell-factory/internal/adapter/command"
	"github.com/hgsg11/paracell-factory/internal/domain/port"
)

const resultPrefix = "RESULT:"

type Runner interface {
	Output(ctx context.Context, command command.Command) (string, error)
}

type Adapter struct {
	Runner Runner
	Root   string
}

var _ port.AgentPort = Adapter{}

func (a Adapter) QueueTicket(ctx context.Context, request port.QueueRequest) (port.QueueReport, error) {
	name := ticketName(request.Ticket)
	output, err := a.Runner.Output(ctx, command.Command{Dir: a.Root, Name: "claude", Args: []string{"-p", queuePrompt(request), "--allowedTools", queueAllowedTools(a.Root)}, UnsetEnv: []string{"PARACELL_CELL"}})
	if err != nil {
		return port.QueueReport{}, fmt.Errorf("queue agent for %s: %w", name, err)
	}
	message, value, found := splitResultLine(output)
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

func (a Adapter) Implement(ctx context.Context, request port.ImplementRequest) error {
	ticket := request.Ticket
	prompt := fmt.Sprintf("Implement development ticket %s as the single source of truth using the paracell-implement skill, "+
		"verify its acceptance criteria, commit, push, and create a PR.\n\n%s "+
		"Write a reference to the issue, %s, in the body of the pull request.", ticket.ID, issueSentence(ticket), issueReference(ticket))
	session := []string{"--session-id", request.SessionID}
	if request.Attempt > 1 {
		session = []string{"--resume", request.SessionID}
	}
	args := append(append([]string{"-p", prompt}, session...), modelArgs(request.Model)...)
	if _, err := a.Runner.Output(ctx, command.Command{Dir: request.Workdir, Name: "claude", Args: args}); err != nil {
		return fmt.Errorf("implementation agent for %s: %w", ticketName(request.Ticket), err)
	}
	return nil
}

func (a Adapter) Resume(ctx context.Context, request port.ResumeRequest) error {
	args := append([]string{"-p", resumePrompt(request), "--resume", request.SessionID}, modelArgs(request.Model)...)
	if _, err := a.Runner.Output(ctx, command.Command{Dir: request.Workdir, Name: "claude", Args: args}); err != nil {
		return fmt.Errorf("resumed agent for %s: %w", ticketName(request.Ticket), err)
	}
	return nil
}

func resumePrompt(request port.ResumeRequest) string {
	var prompt strings.Builder
	fmt.Fprintf(&prompt, "Continue development ticket %s.\n\n%s", request.Ticket.ID, issueSentence(request.Ticket))
	if len(request.Instructions) > 0 {
		prompt.WriteString("\n\nInstructions from a person:\n")
		for _, instruction := range request.Instructions {
			fmt.Fprintf(&prompt, "- %s\n", instruction)
		}
	}
	prompt.WriteString("\nAddress them, verify, commit, and push to the pull request.")
	return prompt.String()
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
