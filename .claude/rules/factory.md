# Software factory

Rules for the code of this repository, the module
`github.com/hgsg11/paracell-factory`. It builds the `paracell-factory`
binary, the Temporal worker that takes a ticket from the GitHub Projects
board through paracell to a merged or closed pull request.

The paracell rules
[`domain-model.md`](https://github.com/hgsg11/paracell/blob/main/.claude/rules/domain-model.md)
and
[`coding-standards.md`](https://github.com/hgsg11/paracell/blob/main/.claude/rules/coding-standards.md)
apply here too, with the exceptions below.

## Layout

- `internal/domain/port` is the whole factory domain. It declares the four
  ports the factory needs from outside and the values they exchange. A
  ticket is passed as `TicketRef`, which holds its ID, repository, and issue
  number:
  - `ParacellPort` for paracell. It only gives commands: `StartTicket`,
    `FinishTicket`, `AbandonTicket`, and `DropTicket` return only an error.
    The factory does not know the Cell directory.
  - `TicketTrackerPort` for the board: which tickets are ready, waiting,
    started, withdrawn, closed as not planned, or merged (`MergedTickets`:
    in the done column, 「マージ済み」 by default, and closed within the last
    day, other than as not planned), whether one carries the failure label,
    the `Mark…` commands that set its status, and `ReportFailure`.
  - `CodeReviewPort` for pull requests, with `PullRequestLookup`, which
    holds the repository and number of the pull request, and
    `PullRequestState`.
  - `AgentPort` for `claude -p`, with `QueueRequest`, `QueueReport`,
    and `ImplementRequest`.
- A value in `internal/domain/port` has no methods. It may have a `New`
  function that rejects values outside its fixed set, as `NewQueueResult`,
  `NewPullRequestState`, and `NewTicketRef` do. The domain declares no entity and no
  decision.
- `internal/workflow` holds the `enqueue`, `dispatch`, `dispatch-tick`,
  `ticket-<id>`, and `implement-<id>` workflows and the table that routes
  each event to the workflows it drives. `internal/workflow/event` declares `event.Port`,
  which delivers events between workflows, and
  `internal/workflow/execution` declares `RunningTicketsPort`, which lists
  the ticket IDs of the running `ticket-<id>` workflows. Both are Temporal
  concerns and stay out of the domain.
- `internal/activity` holds the activities. Each one calls one port method,
  and the agent activities also heartbeat so that a cancel reaches them.
- `internal/adapter` holds the port implementations: `paracellcli`
  implements `ParacellPort` with the `paracell` command, `githubproject`
  implements `TicketTrackerPort` with `gh api graphql` and `gh issue`,
  `githubpr` implements `CodeReviewPort` with `gh pr`, `claude` implements
  `AgentPort` with `claude -p` (the implementation agent through
  `paracell enter`), all through `command`, and `temporal`
  implements `event.Port` with signal-with-start and `RunningTicketsPort`
  with the workflow list.
- `internal/config` reads `paracell-factory.yaml`. paracell does not read it.
- `internal/worker.go` registers the workflows and activities and creates
  the schedules.
- `cmd/paracell-factory` reads the flags and environment, assembles the
  adapters and the worker, and runs it in the paracell workspace. The
  workspace root is `PARACELL_ROOT` when it is set and the working
  directory otherwise, and the command stops with an error asking to start
  in a paracell workspace unless the root holds both `paracell.yaml` and
  `paracell-factory.yaml`.

## Dependencies

- The module does not require the paracell module,
  `github.com/hgsg11/paracell`, and no Go file in it imports a paracell
  package. What it needs from paracell is a method of
  `ParacellPort`, which `paracellcli` carries out with a `paracell` command.
- The contract with paracell is only the command names and arguments, the
  exit code, the `paracell.yaml` at the workspace root, and the Cell branch
  name `<prefix><ticket-id>` that the paracell README promises. The factory
  does not know the Cell directory: it runs the implementation agent with
  `paracell enter <ticket-id> -- claude ...`, which needs paracell 3.2.0 or
  later.
  The `paracell` command is found on `PATH`. Exit code 0 is success; any other exit code is
  an error that carries the standard error.
- `internal/domain` imports only the standard library.
- `internal/package_layout_test.go` checks these rules.

## Ticket IDs

- Keeping ticket IDs unique is the ticket tracker's job. `TicketTrackerPort`
  returns a `TicketRef` for each issue on the board, and its ID is unique
  among them. `githubproject` uses the issue's `fullDatabaseId`. The factory
  neither makes nor stores an ID.
- The factory handles every issue on the board, whatever its repository; it
  has no list of repositories. A ticket changes one repository, the one
  that holds its issue.
- Each adapter uses the part of `TicketRef` it needs: `paracellcli` passes
  only the ID to paracell, the `claude` adapter runs the implementation
  agent with `paracell enter <id>`, and `githubproject` runs `gh issue … --repo <repository> <number>`. The
  workflow ID is `ticket-<id>`, and its memo `issue` holds
  `<owner>/<repo>#<number>` so that a person can tell the issue in
  `temporal workflow list`.
- `githubpr` looks for the pull request among the open pull requests of
  the repository that holds the issue: the one whose head branch ends with
  the ticket ID, with no letter or digit right before it. It reports none
  when it finds none and an error when it finds more than one.
- The implementation agent always runs in a Cell, so its prompt uses no
  skill and does not check for the Cell: it tells the agent how to read the
  issue, that the repositories are the git worktrees under the current
  directory, to take the pull request base from the branch's upstream, and
  how to push and open the pull request. The queue agent uses the
  paracell-queue skill, which reads the issue by the ticket ID, so the
  `claude` prompts tell the agent the issue and the paracell ticket ID
  apart, and the queue prompt lists the running tickets with their issues.

## Who does what

- The ticket tracker adapter `githubproject` owns the status. The Status
  column of a card on the board is the only record of a ticket's status,
  and only `githubproject` knows the column names and the name of the
  Status field.
- `githubproject` also decides which issues are ready, waiting, started,
  withdrawn, closed as not planned, or merged (in the done column and
  closed within the last day, other than as not planned), and writes the
  stage in a failure comment from the card's column. This is an exception to the rule in
  `domain-model.md` that an adapter does not decide what values mean: the
  board is the factory's ticket store and its columns carry the meaning.
  The finish workflow runs `paracell done` for each merged ticket without
  moving its card, which is already in the done column. The factory does
  not record whether a ticket was cleaned up, so the same card may get
  `paracell done` again until a day has passed since its issue closed, and
  the board's 「Item closed」 workflow may stay on.
  Which tickets the factory handles is not known to the adapter: they are
  the running `ticket-<id>` workflows, and the workflow passes their ticket
  IDs in.
- A workflow runs steps and waits: it calls activities, waits on signals
  and timers, and publishes events. It branches on the values ports return,
  on signals, and on errors. The order of the `Mark…` calls in the
  `ticket-<id>` workflow is the only thing that keeps the transitions in
  order. A workflow keeps only working values, such as the pull request
  and whether an abandon was asked for.
- A ticket carries only its ID (with the repository and number of its
  issue). The `implement-<id>` workflow takes the ticket, runs the agent in
  its Cell until it opens a pull request, and returns it; it keeps no state
  and writes nothing on the board, and the `ticket-<id>` workflow that calls
  it moves the card. The Claude session ID is not stored: the `claude`
  adapter derives it from the ticket ID.
- What the implementation agent may do is set in `paracell-factory.yaml`
  (`implement.permissionMode`, `allowedTools`, `disallowedTools`). The
  `claude` adapter holds it and passes it to `claude -p` as it is; it is not
  a workflow value and is not in `ImplementRequest`. The factory gives no
  default, and the queue agent's tools stay fixed in the adapter.
- An activity calls a port and returns its result. It holds no rule.
- An adapter fetches and stores, and owns the text it writes for people,
  such as issue comments and agent prompts.

## The board holds the status

- `Mark…` sets the card's Status to the column of that status and writes
  nothing when the card is already there, so an activity retry may call it
  again. When a person moves a card, the factory does not write it back;
  the column the person chose is the status.
- A failure is not a status. The factory adds the failure label and writes
  one comment, and the card stays in the column where it stopped. It does
  so only for a queue rejection caused by the ticket and for a failed
  `paracell abandon`, whatever the reason; it never comments again while
  the label is on. The `StartTicket` and `AbandonTicket` activities run
  once without a retry. A failed start leaves the ticket in the queued
  column for the next dispatch. An error in `enqueue` is retried by the
  next run. Any other error in a `ticket-<id>` workflow is retried by the
  activity's retry policy, and when that gives up, the workflow ends as
  Failed with no label and no comment; a person finds it with
  `temporal workflow list` and finishes the ticket by hand.

## No aggregate, no version

- The factory domain has no aggregate root, so the version rule in
  `domain-model.md` has nothing to apply to. Every other rule in
  `domain-model.md` and `coding-standards.md` applies to the factory,
  except the adapter exception above.

## Releases

- `.github/workflows/test.yml` builds, vets, and tests every pull request
  and every push to `main`.
- Pushing a `v*` tag runs `.github/workflows/release.yml`, which tests and
  then releases `paracell-factory_<os>_<arch>.tar.gz` with GoReleaser from
  `.goreleaser.yml`.
- `internal/build_config_test.go` checks these files.
