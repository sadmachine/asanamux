# Changelog

## Unreleased

### New

**Free the memory of parked panes.** Chats, readers, and Hunk windows of
tickets you are not using are suspended and come back in the same place when
you return. Press `enter` on a suspended chat to resume it. Set the limits
with `suspend.after` and `suspend.max_running`.

**Read Inbox tickets before adding them.** Press `T` on an Inbox row to open
its ticket.

**See more of each Inbox ticket.** Inbox rows show the project, section, and
due date below the title.

**Pick up after a tmux restart.** When tmux restarts, the sidebar offers to
resume the chats that were running before.

**Run any sidebar action by name.** Press `:` to open the command palette,
type part of an action, and press `enter` to run it.

**Toggle between two tickets.** Press `tab` in the sidebar to return to the
ticket you had open before; press it again to go back.

**Jump to the ticket that needs you from anywhere.** `asanamux next`
switches to asanamux and shows the next Needs-you ticket. Set
`@asanamux-next-key` to bind it in tmux, and add `@asanamux-needs` to your
own status line to see the count.

**Check tickets from any shell.** `asanamux status` lists each open
ticket's group, age, and reason. Add `--json` for scripts.

**See how long tickets have needed you.** Needs-you rows show the time
since their reason last changed, such as `3h`, beside their key. The sidebar also
publishes every ticket's status to `status.json` next to `state.json`.

**See uncommitted work in asanamux.** A `±` before a ticket's ID means its
worktree or a nested repo has uncommitted changes. The ticket summary's
Repos card says so too.

**Open asanamux from tmux.** Install the TPM plugin and press prefix then `a`.

**Choose your ticket reader and draft editor.** Set `ticket.read` and `comment.review` in config.

**Read commit descriptions below Hunk.** Open a commit in asanamux review
to see its description alongside the diff. Press `+` in the sidebar to read
the full message and `Esc` to return.

**Edit extra context in asanamux.** Press `c`, tab to **Extra context**, and
use the arrow keys to move through wrapped text and pasted lines. Press
`Tab` or `Shift+Tab` to leave the field.

**Choose agent effort in asanamux.** Press `c` and tab to **Agent effort**
to choose low, medium, or high for Claude or Codex. The next chat remembers
your choice.

**Wait for feedback in asanamux.** Press `w` after asking for review.
A new comment from someone else moves the ticket to **Needs you**. Press
`T` to read it and `a` to acknowledge it.

**Filter and jump through the asanamux sidebar.** Press `/` and type part
of a ticket's title or ID to narrow the list; `enter` keeps the filter and
`esc` clears it. `g` and `G` jump to the first and last row.

**Choose a model in asanamux.** Press `c`, choose Claude or Codex under
**Agent**, then tab to **Model** and use the arrow keys. Each agent remembers
its own selection.

**Inspect failed merge requests in asanamux.** Press `enter` on a failed
`mr` row to see command output by repo and suggested fixes. Press `n` to
review the target before retrying repos without saved links.

**Run background checks in asanamux.** Add a `check` step to a profile.
Exit 0 completes it and 1 waits a minute before retrying. Set `auto = true`
to start automatically and keep retrying through network errors, as in
the example Fuse release check.

**Reload asanamux without losing your chats.** After installing a new
`asanamux` or editing its config, press `R` in the sidebar. It restarts on
the new binary and config while chats, steps, and Hunk windows keep running.

**Repeat work in asanamux.** New commits reopen review and manual agent
steps such as dev push and flag optional ticket comments with `?`. Press `n` on a completed step to repeat it, or on a
blocked MR to review outgoing commits or push reviewed changes.

**Select an asanamux ticket from the command line.** Add `--select` to
`asanamux add` during handoff, or run `asanamux select 3141` to switch
to an open ticket on the next sidebar refresh.

**See where you are in asanamux at a glance.** Each pane's top border now
names what it shows, the status line shows the keys for the selected row,
and `M-s` takes you back to the sidebar from any asanamux pane. Change or
turn off the key with `sidebar.focus_key`.

**A summary card for each asanamux ticket.** Press `enter` on a ticket
with nothing waiting on you to see its steps, what to do next, and cards
for its repos, commits, handoff note, chats, and merge requests. A new
session opens on a welcome that checks the tools asanamux needs.

**Jump between tickets in asanamux.** Press `{` or `}` to skip directly to
the previous or next ticket. If a chat is open, the work pane follows
the selection when the new ticket has a live chat.

**Read a ticket beside your work in asanamux.** Select a row in the sidebar
and press `T` to open its ticket in asanamate’s single-ticket reader. Move
between tickets to update the reader, or press `T` again to close it.
The shortcut requires `asanamate` on your `PATH`.

### Changed

**Archiving a ticket closes all its panes.** Its reader, Hunk window, and
splits now close along with its chats and steps. asanamux also closes parked
panes left over from tickets archived earlier.

**Acknowledge a reply with `a` in asanamux.** `w` now only starts or
cancels a feedback wait. On a ticket with a reply it points you to `a`
instead of clearing the reply.

**Running or marking a step acknowledges a feedback reply.** A ticket no
longer stays under Needs you for a reply you already acted on, so a merge
request wait moves it to Waiting and auto steps such as release can start.

**Friendlier asanamux dialogs.** The new chat form (`c`) explains fix and
explore, says what the prompt is built from, and keeps the line breaks of
pasted context. `?` groups the keys and dims the ones that do not apply to
the selected row, and the review note box (`N`) no longer hides Hunk.

**Enter no longer runs a step in asanamux.** Enter on a ready step now
shows the ticket summary. Press `n` on the step to run it.

**Finish a chat step from Asanamux.** Press `n` when a fix chat is holding
up the next step. The dialog names what starts next. Press `Enter` to mark
the fix done and continue, or `Esc` to leave it open.

**Asanamux retries rejected ticket pushes.** Start the `mr` step as usual.
If the remote ticket branch advanced, asanamux fast-forwards or merges
cleanly and retries once. Press `enter` on a failed row to see what stopped it.

**Asanamux waits for merge requests to close.** Press `n` on the MR step
to open requests. The step stays running until the provider reports every
linked request closed or merged.

**A clearer asanamux sidebar.** Each ticket now says why it needs you, such
as `claude idle` or `comment draft ready`, with a step bar and the key that
answers it, and the selected ticket shows its steps, chats, and
commits. Press `l` to keep a tree open or `h` to keep it folded.

**Asanamux keeps panes with their ticket.** Open a reader with `T` or split
a shell beside your work, then switch tickets with `j` and return with `k`.
Your panes return in their previous positions and sizes, with processes still running.

**Asanamux pins Waiting to the bottom of the sidebar.** Tickets waiting
for a merge or release stay folded below all other groups. Select
**Waiting** and press `enter` to expand the section upward.

**Asanamux distinguishes waiting from active work.** Watch the sidebar
during a release check or merge request. A clock marks passive waits,
a spinner marks active checks, and failed checks or merge conflicts
move the ticket to Needs You until the provider reports recovery.
