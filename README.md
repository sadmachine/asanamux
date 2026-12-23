# asanamux

asanamux runs tickets through a coding-agent workflow inside tmux. It
keeps one list of the tickets handed to it, the agent chats under each
ticket, and the stage each ticket is at, from the first chat through a
commit-by-commit review in [Hunk](https://github.com/modem-dev/hunk) to
merge requests and cleanup.

Configure commands for your ticket tracker, coding agents, and merge
requests. The example uses asanamate and GitLab.

## Requirements

- tmux 3.2 or later
- git
- [asanamate](https://github.com/sadmachine/asanamate) on `PATH` for the default ticket reader, draft review and feedback commands
- Hunk 0.25 or later, for review
- the agent CLIs you configure (Claude Code, Codex, ...)

## Install

Install the CLI on your `PATH` with Go 1.26.7 or later:

```sh
go install github.com/sadmachine/asanamux/cmd/asanamux@latest
```

From a checkout, run `go install ./cmd/asanamux`. Tagged
[releases](https://github.com/sadmachine/asanamux/releases) package binaries
for Linux and macOS on amd64 and arm64. Verify the archive against
`checksums.txt` and put the extracted `asanamux` on your `PATH`.

Existing users can keep their config, state, and asanamate actions.
For a new setup, copy [examples/config.toml](examples/config.toml) to
`~/.config/asanamux/config.toml` and adjust it.

### Focus events

Some programs, such as asanamate's reader, pause background work while
their pane is not focused. tmux tells them only with this option, which is
off by default. asanamux does not change it:

```tmux
set -g focus-events on
```

Restart a program after turning this on if it was already running.

### Optional tmux binding

Add these lines before the [TPM](https://github.com/tmux-plugins/tpm)
initialization line in `~/.tmux.conf`:

```tmux
set -g @plugin 'sadmachine/asanamux'
set -g @asanamux-key 'a'
```

Reload tmux config and press prefix then `I` to install the binding.
Press prefix then `a` to open or switch to the asanamux session.
Choose another key before loading the plugin if `a` is already bound.
TPM manages the binding. Install and update the CLI separately.
Without TPM, add `run-shell '/absolute/path/to/asanamux.tmux'` instead.

To jump to the next ticket that needs you from any session, also set
`@asanamux-next-key` before the plugin loads. It has no default:

```tmux
set -g @asanamux-next-key 'N'
```

Prefix then `N` runs `asanamux next`. Each press shows the next Needs-you
ticket after the current one, wrapping around, and switches to the
asanamux session. When nothing needs you, tmux says so and stays put.

The sidebar keeps the Needs-you count in the global `@asanamux-needs`
option. Show it in your own status line; tmux treats 0 as false, so it
hides when nothing needs you:

```tmux
set -g status-right '#{?@asanamux-needs,⚑ #{@asanamux-needs} ,}%H:%M'
```

## Use

```sh
asanamux add --id 3141 --title "Fix nav overflow" --branch update/3141-nav \
  --repo ~/Sites/ops/ficpa --url https://app.asana.com/... --context-file ticket.md
asanamux            # open (or attach to) the asanamux tmux session
```

`asanamux add` hands a ticket over, or updates one already handed over.
Use `asanamux add --select` to select the ticket after adding or updating it.
Use `asanamux select 3141` to switch to an existing ticket without changing
its details. Missing and archived tickets return an error.

Both commands queue a one-time selection. The latest request wins. The
sidebar applies it on startup or the next refresh after any dialog closes.
It opens Waiting or clears a filter if needed to reveal the ticket. Neither
command attaches to tmux. Run `asanamux select 3141 && asanamux` to attach too.

From asanamate, this action hands off the selected ticket and opens asanamux:

```toml
# ~/.config/asanamate/actions/asanamux.toml
name = "Hand to asanamux"
key = "m"
mode = "foreground"
repo = true
command = 'asanamux add --select --id "$ASANAMATE_GID" --title "$ASANAMATE_TITLE" --url "$ASANAMATE_URL" --branch "$ASANAMATE_BRANCH" --repo "$ASANAMATE_REPO" --context-file "$ASANAMATE_TICKET_MD" && asanamux'
```

`asanamux status` prints each open ticket's group, how long it has held
its reason, its short ID, title, and reason, from the `status.json` the
sidebar publishes. Name ticket IDs to show only those. When the file is
more than two minutes old, the table starts with a note that the sidebar
is not running. With no file yet, it exits 1.

`asanamux status --json` prints the file itself for scripts: `version`,
`updated_at`, `server` (the tmux server), `counts` by group (`needs_you`,
`working`, `waiting`, `waiting_feedback`, `done`), and `tickets`, each
with `id`, `title`, `url`, `branch`, `group`, `stage`, `reason`, `since`,
`dirty`, and `chats` (`id`, `provider`, `live`, and `suspended` when the
chat is suspended; it still counts as live). Check `updated_at`
yourself to judge whether it is current.

The `asanamux` session has the sidebar on the left and the work pane on
the right. Every chat, Hunk window, and step runs in its own pane, parked
in a hidden `asanamux-park` session; selecting a row swaps its pane into
the work pane, so switching tickets keeps everything as you left it. Panes
parked for long are [suspended](#suspended-panes) to free memory.

asanamux styles its own session: each pane's top border names what it
shows, such as `3141 Fix nav overflow › fix › claude working`, and the
status line shows the mode, where the cursor is, how many tickets need
you, and the keys for the selected row. Press `M-s` (`sidebar.focus_key`)
in any asanamux pane to return to the sidebar; in other sessions the key
passes through.

A ticket with nothing of its own to show opens its summary card: its
steps left to right, what to do next and the sidebar key for it, and
cards for its repos and any uncommitted changes, commits and their review, handoff note, chats, merge
requests, and ticket details. With no ticket selected, the work pane
welcomes you with a check of the tools asanamux runs.

After `go install` or a config edit, press `R` to reload. The sidebar
checks that the new binary loads your config, then restarts itself and the
ticket summaries on it. Chats, steps, and Hunk windows keep running, and
suspended panes stay suspended. When
the check fails, the sidebar stays and shows the error.

### Inbox

Set an asanamate filter in your asanamux config to pin **Inbox** above the queue.

```toml
[inbox]
filter = "is:open"
repo = "~/Sites/ops/ficpa" # Optional starting value for the checkout field
```

Inbox starts collapsed. Press `g`, then `Enter` to expand it. It refreshes on
expansion and every minute using `asanamate list --filter`. Open and archived
asanamux tickets are excluded. An empty filter disables the Inbox.

Each candidate shows its title and the last four digits of its ID, then its
project, section, and due date when known. Press `T` to toggle its reader
without adding it; `T` on another candidate switches the reader to that one.
The reader closes when you leave the Inbox.

Press `Enter` on a candidate, confirm the checkout path, and tab to the branch
field. A fix chat needs a branch. Press `Enter` to add and select the ticket
or `Esc` to cancel. Promotion runs `asanamux add --select --new-only`, so a
concurrent addition cannot overwrite existing work. Configure `ticket.show`
to fetch ticket text for chats. Promotion saves no offline context file.

### Queue

The sidebar groups tickets into **Needs you** (an agent waiting, a step
ready or failed, a reply, a draft waiting, or done but unpushed), **Working**,
**Waiting for feedback**, **Done**, and **Waiting**. The **Waiting** section
stays pinned to the bottom of the sidebar and expands upward. It starts
collapsed and holds tickets waiting for a merge or a background check
such as release.
Every other section starts expanded. Select any section header and press
`enter` to toggle it. Polling continues while collapsed. Failed checks and merge conflicts move to **Needs you**.

Each ticket that is not done takes two lines: its title and the
last four digits of its ID, marked `±` when its worktree or a nested
repo has uncommitted changes, then a bar with one cell per step and why the
ticket is where it is, such as `claude idle` or `comment draft ready`,
with the key that answers it. Needs-you tickets show on the right, before
that key, how long they have waited for the same reason, such as `3h`;
the time survives sidebar reloads. Working chats show their age on the
right.
A thin line separates tickets within each group.

The selected ticket shows its tree while you move through its rows.
Moving to another ticket folds the previous tree. Press `l` to keep a tree
open or `h` to keep it folded for the rest of the session. Each chat sits
under the step named after its kind, other chats
follow under `chats`, and an open review lists each commit with its repo name
and marks the next one to read.

Switching tickets parks the current work pane and all splits in the sidebar
window, including manual tmux splits, ticket readers, and draft editors.
Return to restore the ticket’s work pane, split positions, sizes, and
sidebar width. If splits were added or closed while parked, the remaining
splits open side by side with the commit description below the work pane.
Manually closed splits stay closed. Pane links survive sidebar reloads
for the life of the tmux server.

When the tmux server restarts, asanamux forgets the old pane links, since
the new server reuses their IDs. It then lists the chats that were running
before the restart and can resume, and asks whether to resume them:
`enter` resumes them all, `esc` skips. Running command steps fail as
"pane closed before it finished", as when their pane closes.

If no saved work pane is available, the sidebar shows the chat needing
attention, then the newest live chat, or the ticket summary. Browsing
keeps focus in the sidebar and never starts or resumes a chat.

### Suspended panes

A parked chat, ticket reader, or Hunk window still uses memory. asanamux
looks at the parked panes once a minute and suspends some: it stops the
program and leaves a small placeholder in the same tmux pane, so the
ticket's splits and sizes stay as they were.

- Panes of tickets in **Waiting** and **Waiting for feedback** are suspended
  after a minute. Their merge, release, and feedback checks run in the
  sidebar and go on as before.
- Panes of **Done** tickets are suspended after `suspend.after`, or sooner,
  oldest first, while more than `suspend.max_running` parked panes run.
- Panes of **Needs you** and **Working** tickets are suspended only when
  there are still too many after that.

Select a ticket for half a second and its reader and Hunk window open again.
A chat shows `claude suspended 3h ago · enter to resume`: press `enter` on
its row, or in the pane, to resume it. Agent steps, drafts, and review notes
sent to a suspended chat resume it first and wait until it is ready. A
restore that fails says why in the pane; press `enter` there or come back to
the ticket to try again. A draft for a ticket you are not on opens when you
select that ticket.

asanamux suspends a pane only when it can bring it back:

- A chat needs a recorded session ID, a resume command, and an agent that
  `agents.command` reports idle or completed, at an empty prompt.
- A Hunk window needs to have no notes, since Hunk keeps them only in memory.
- A reader needs to have no text box open. Draft editors that have opened are
  never suspended, since unsaved text would be lost.
- Steps and their output, splits you made, and panes on screen are never
  suspended.

Panes that must keep running can exceed `suspend.max_running`. Readers and
Hunk windows open again at the top. A resumed chat has its conversation, but
not background commands its agent had left running.

| Key | Action |
| --- | --- |
| `↑`/`↓`, `j`/`k` | move one row |
| `{` / `}` | jump to the previous or next visible ticket from any row |
| `tab` | return to the ticket you had open before this one; press again to go back |
| `←`/`→`, `h`/`l` | collapse or expand a ticket or a section. Expanding shows completed review commits. Collapse once to hide those commits, twice to fold the ticket |
| `g` / `G` | first or last row |
| `/` | filter tickets by title or ID as you type; `enter` keeps the filter, shown in the status line, and `esc` clears it |
| `enter` | show the row and focus it: a chat, a commit in Hunk, a running step, or a step's newest chat; on a ticket, the waiting or idle chat it needs you for, else the ticket summary, which keeps focus in the sidebar; resumes a stopped chat; never runs a step |
| `T` | toggle the highlighted ticket’s own reader beside the work pane using `ticket.read` |
| `c` | start a chat: fix (in the ticket worktree) or explore (in the repo, no branch); the form says what the prompt is built from, and its extra context takes pasted text, line breaks kept |
| `C` | choose a linked conversation from asana-sessions and resume it |
| `n` | run the selected step, inspect a blocked MR, or confirm a repeat of a completed step. On the ticket row, run the next ready step. If a chat step has an existing chat, confirm with `Enter` to mark it done and start the step named in the dialog, or cancel with `Esc` |
| `x` | mark the selected step done, skipped, or back to computed |
| `r` | open the first unreviewed commit, or show all reviewed commits and open the first |
| `space` | mark the selected commit reviewed and open the next unreviewed commit on this ticket |
| `]` / `[` | next or previous commit |
| `+` | expand the commit message shown below Hunk. Scroll with `j`/`k` or arrow keys, jump with `Home`/`End`, and press `Esc` to return |
| `N` | paste a review note about what Hunk shows into the fix chat, without sending it; the note box opens at the sidebar's foot so Hunk stays in sight |
| `w` | wait for feedback, or cancel the wait |
| `a` | acknowledge a reply, moving the ticket out of **Needs you**; running or marking a step also acknowledges it |
| `d` | dismiss the ticket's draft badge |
| `K` | look for merged worktrees to remove now |
| `A` | archive the ticket after you confirm; closes all its panes (chats, steps, reader, Hunk, and splits) and removes its worktree when clean and merged |
| `R` | reload: restart the sidebar on the installed `asanamux` and config; chats, steps, and Hunk keep running |
| `:` | open the command palette: type part of an action's name or description, choose it with `↑`/`↓`, and press `enter` to run it; actions that do not work on the selected row are dimmed |
| `?` | list every key by group, dimming those that do not work on the selected row, with a legend of the sidebar's glyphs |
| `q` | detach |

Press `c`, choose **Agent**, then tab to **Model**. Use `←`/`→` or space to
cycle through Claude aliases or models listed in the local Codex cache
(`$CODEX_HOME/models_cache.json`, normally under `~/.codex`). If that list
is unavailable, Codex shows a built-in shortlist. **Default** lets the CLI
choose. Each agent remembers its last selection. Resuming a chat reuses
the model you chose when starting it.

For a fresh prompt, press `c`, then `Shift+Tab` and `Space` to enable **No context**.
Only pasted or typed text and an explicitly selected handoff go into the prompt.
Leave both empty to open a blank chat. The chat keeps its ticket, working
directory, provider settings, and environment. asanamux sets `ASANA_SESSIONS_TASK`
to the ticket ID by default so installed asana-sessions hooks can link it.

Press `C` on a ticket or any of its rows to list linked Claude and Codex chats.
Use `j`/`k` or the arrows and press `Enter`. A live local pane gets focus.
Otherwise `asana-sessions open` checks the link and activity, then resumes in
the original directory. Follow any confirmation prompts in the pane.
Newly imported chats appear under **chats** as explore chats.

Select a stopped chat and press **Enter** to resume it. For Codex, the
sidebar saves the session ID when the agent source reports the matching
live tmux pane and directory. With the example config, chats missing an ID
show **resume · pick session**. Press **Enter** and choose the conversation
in Codex’s picker for that directory.

Tab to **Agent effort** for `claude` or `codex`. Use the arrow
keys (`←`/`→`) or space to choose **low**, **medium**, or **high**. New chats
start at medium until you choose a level, then remember your last choice.
Resuming a chat keeps its own effort level.

In **Extra context**, use the arrow keys to edit text across wrapped and pasted
lines. Press `Tab` or `Shift+Tab` to change fields. `Enter` starts the chat.

During review, Hunk shows the subject. The description appears below the diff
and follows `[` and `]`. It uses up to a quarter of the work pane and disappears
for commits without a body. Press `+` in the sidebar to read the full message.

Change keys in `[keys]`, by action name: `prev_ticket`, `next_ticket`, `last_ticket`, `top`, `bottom`, `filter`, `show`, `ticket`, `chat`, `sessions`, `next`, `mark`,
`review`, `reviewed`, `next_commit`, `prev_commit`, `description`, `note`, `feedback`, `dismiss`,
`cleanup`, `archive`, `reload`, `palette`, `help`, `quit`. The status line and the `?` list show
the keys you set. Each key serves one action; a key you gave another
action before `prev_ticket`, `next_ticket`, `last_ticket`, `palette`, `ticket`, `top`, `bottom`, `filter`, `description`, or `feedback` existed stays yours, and
that action loses its default key, and the arrows, `h`, `j`,
`k`, `l`, and `ctrl+c` stay reserved for moving around.

## Waiting for feedback

After posting a review request, press `w` on the ticket. Asanamux records
the latest comment from someone else and checks once a minute while the
sidebar runs. Your own follow-ups, edits, and assignment changes don't count.
A new comment moves the ticket to **Needs you** with the author's name.

Press `T` to read it. Press `w` to acknowledge the reply or cancel a wait.
Opening the ticket leaves the alert intact. Both states survive restarts,
protect the worktree from cleanup, and pause new automatic steps. Running
steps and chats continue. After another review request, press `w` again.

The default command requires a version of asanamate that supports
`show --format feedback`. A custom `comment.feedback` command receives
`{id}` and prints the newest comment by someone else as JSON, for example
`{"id":"123","author":"Sam","created_at":"2026-10-01T10:00:00Z"}`, or
`null` if none exists. Exit nonzero on failure. A failed poll keeps the
checkpoint and retries on the next scan.

## Workflow

A ticket follows the steps of the first profile whose `match` command
exits 0 in its repo. Step types:

| Type | What it does | Done when |
| --- | --- | --- |
| `chat` | an agent works on the ticket; `prompt` is added to every chat of the same name, such as `fix` | you mark it with `x` |
| `review` | lists every commit across the touched repos for Hunk | every commit is reviewed |
| `agent` | sends `prompt` to the newest fix chat (or starts one) and presses Enter | `check` exits 0 (checked every minute) |
| `command` | runs `run` in its own pane in the worktree | the pane exits 0 |
| `draft` | asks the agent to write a comment to a file, then saves it with `comment.draft` and reloads the ticket’s existing reader for review, opening a new pane if needed | the draft is saved |
| `mr` | asks for a target (first is default), runs `create` in each touched repo | the provider reports every created request closed or merged |
| `check` | runs `check` immediately in the background, then once per minute while waiting | exit 0 completes, 1 waits, other exits retry automatically with `auto = true` |

Asanamux sends prompts verbatim after expanding placeholders. For profiles
shared by Claude Code and Codex, name skills in plain language, such as
`Use the fuse-dev-push skill to push this ticket branch to dev.` Codex
reserves leading slash commands for its own commands.

Steps run only when you trigger them, unless `auto = true`. Review opens
once the ticket has commits and reopens when new commits arrive; `mr`
opens once every touched repo is pushed. Other steps open when the steps
before them are done or skipped, or after the step named in `after`.

### Repeat work and resolve blocked MRs

After testing, commit fixes on the same branch. Review reopens for new
commits. Manual agent steps such as `dev push` remember the branch tips
they started with and become ready again once prerequisites pass. The
first unfinished step remains the current stage. Existing comments and
open MR links stay in place.

Select a completed agent, command, draft, or check and press `n`, then
`Enter`, to repeat it when prerequisites are met. This also works for
older completions with no saved branch tips. Finish or dismiss an existing
comment draft before drafting another.

A `?` beside a completed ticket comment suggests an optional follow-up
after new commits. Once earlier steps finish, press `n` on the comment,
then `Enter` to draft or `s` to skip this round. The next change brings
the suggestion back. A suggestion never blocks the MR.

The MR row shows the unpushed count. Press `n` there for details. Press
`r` to review outstanding commits. Once every outgoing commit is marked
reviewed, `y` pushes the confirmed commits to the ticket branch on
`origin`. This updates open requests. Run `dev push` separately to merge
into dev. Asanamux checks every repo before pushing and never force-pushes.
If a later push fails, earlier repos may already be updated.

Press `n` again to choose a target for a new MR. After the provider confirms
closure, you can use the same picker for a follow-up. Starting a follow-up
replaces tracked links and resets checks that depend on the MR.

### Tracking merge requests

Print the merge request URL on the last line of `create` output. Every
minute, asanamux matches those URLs against `pull_requests.commands`.
Open, draft, and missing requests keep the step running. The sidebar spins
while a provider reports pending CI or mergeability checks. Otherwise it
shows a clock while waiting for merge. Failed checks and merge conflicts
move the ticket to Needs You. Polling continues, so a successful rerun or
resolved conflict clears the failure on refresh.

When Git rejects a ticket branch push with `non-fast-forward` or
`fetch first`, asanamux fetches that branch from `origin`. It fast-forwards
or creates a clean merge commit, then reruns `create` once. It never
force-pushes. Keep custom commands safe to retry after a rejected push.
Recovery requires a clean checkout of the ticket branch, a single remote
named `origin` with matching fetch and push URLs, and Git 2.38+ for
`merge-tree --write-tree`. Conflicts stop recovery before the merge.

On a failed `mr` row, press `enter` for the target, failure details by
repo, and suggested fixes. Scroll with `↑` and `↓`, or press `end` for
the last line. Press `n` to choose a target again, then `enter` to retry.
The previous target is preselected when available. Repos with saved MR
links are skipped. Check for an existing MR before retrying if the
command failed after creating one.

Failed attempts save up to the last 8 KiB each of stdout and stderr per
repo in local ticket state. Keep secrets out of `create` output. Older
failures show only the previously saved summary.

A `check` step runs without a pane or agent. It has a one-minute timeout.
With `auto = true`, errors and timeouts leave the check running. The sidebar
shows the last error until the command exits 0 or 1. Previously failed
automatic checks resume on the next poll. For manual checks, press `n` to
retry after an error.

Use an executable or explicitly invoke
a shell. For example, to wait for two branch tips to have identical trees
in the ticket worktree, add this to a profile:

```toml
[[profiles.steps]]
type = "check"
name = "same contents"
check = ["git", "diff", "--quiet", "origin/main", "{branch}", "--"]
```

For merge verification, copy the Fuse `release` step from the
[example config](examples/config.toml). It uses `after = "mr"` and
`auto = true`. A check following an MR gets both currently touched repos
and repos from the saved MR links in `ASANAMUX_REPOS`. The script fetches
the target branch and checks ancestry in each repo, even after the branch
disappears from the ahead list. A merge into `next` alone leaves it
running. Reopening an MR resets its dependent checks.

Touched repos are the ticket worktree and each `repos` pattern under it
that has commits on the ticket branch ahead of `base`. `labels` name the
change from those repos, shown on the ticket and available to prompts as
`{labels}`.

Every `cleanup.interval`, asanamux offers to remove worktrees that are
clean and merged into `cleanup.merged_into` in every touched repo. A merged
request also counts for squash merges unless a `check` depends on that MR.
In that case cleanup requires confirmed closure, completed or skipped
checks, and Git ancestry. A fresh worktree without commits is never
offered. Cleanup never deletes branches.

Archiving a ticket, or removing its worktree this way, closes all its
panes. Once a minute asanamux also closes parked panes nothing will show
again: any left from archived tickets, Hunk windows on a repo that no longer
exists unless they hold notes, and exited panes no open ticket uses.

## Config

`$XDG_CONFIG_HOME/asanamux/config.toml` (default `~/.config`). Commands
are argv arrays, run without a shell. `{id}`, `{branch}`, `{target}`,
`{repo}`, `{path}`, `{session_id}`, and `{labels}` are replaced in each
element, and a leading `~/` becomes your home directory.
Both interactive commands require `{id}` in an argument. The default
reader expects numeric Asana IDs. For other trackers, configure both
commands to accept your IDs, such as `OPS-42`, and set the show, draft,
and feedback commands for the features you use.

| Key | Purpose |
| --- | --- |
| `ticket.read` | open the ticket pane, defaults to `asanamate read {id}` |
| `comment.review` | open a saved draft, defaults to `asanamate read --comment {id}` |
| `ticket.show` | print the ticket's text and comments as Markdown |
| `comment.feedback` | [check for replies](#waiting-for-feedback), defaults to `asanamate show --format feedback {id}` |
| `comment.draft` | save a comment draft from Markdown on stdin; fail when one exists |
| `comment.draft_exists` | exit 0 while a draft waits, 1 when not (optional) |
| `agents.command`, `agents.states` | list running agents in [asanamate's agent source format](https://github.com/sadmachine/asanamate/blob/main/docs/extensions.md#agent-sources) |
| `pull_requests.commands` | look up merge requests with [asanamate's pull request protocol](https://github.com/sadmachine/asanamate/blob/main/docs/extensions.md#pull-requests) |
| `agent.providers.<name>.command` | start the agent; the prompt is its last argument |
| `agent.providers.<name>.resume` | resume a chat by `{session_id}` |
| `agent.providers.<name>.session_arg` | arguments that set the session id at start |
| `workspace.create` | create or find the ticket worktree and print its path last; gets `ASANAMUX_REPO` and `ASANAMUX_BRANCH` |
| `workspace.remove` | remove a worktree (default `git -C {repo} worktree remove {path}`) |
| `cleanup.interval`, `cleanup.merged_into` | how often to look for merged worktrees, and the ref they must be merged into |
| `suspend.after` | how long a **Done** ticket's pane stays parked before it is [suspended](#suspended-panes); `"2h"` by default, `"0"` for no time limit |
| `suspend.max_running` | how many parked panes may keep running, 8 by default; 0 for no limit. With both limits off, nothing is suspended |
| `symbols` | `nerd` (needs a [Nerd Font](https://www.nerdfonts.com)), `unicode`, or `ascii` glyphs, as in asanamate; default `unicode` on a UTF-8 locale, else `ascii` |
| `sidebar.width` | sidebar columns (default 36) |
| `sidebar.focus_key` | tmux key that returns to the sidebar from any asanamux pane (default `M-s`; `""` binds none) |
| `keys.<action>` | keys for an action |
| `[[profiles]]` | `name`, `match`, `base`, `repos`, `env`, `prompt`, `labels`, `options`, `steps` |

Agent panes get `ASANAMUX_TICKET_ID`, `ASANAMUX_BRANCH`,
`ASANAMUX_WORKTREE`, `ASANAMUX_HANDOFF_FILE` (where an agent writes a
handoff note for later chats), and the profile's `env`. Step commands get
those plus `ASANAMUX_REPOS` (one path per line), `ASANAMUX_LABELS`, and,
for `mr`, `ASANAMUX_TARGET`.

## State

`$XDG_STATE_HOME/asanamux/` (default `~/.local/state`): `state.json`
with tickets, chats, steps, and reviewed commits, plus each ticket's
prompts, context, handoff note, and draft under `tickets/<id>/`. The
sidebar also publishes each ticket's group, reason, and age to
`status.json` (see `asanamux status`). Files are private to you.
