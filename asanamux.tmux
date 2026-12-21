#!/bin/sh
set -eu

# bind binds key in the prefix table to run asanamux with args.
bind() {
    tmux bind-key -T prefix -- "$1" run-shell -b \
        "if command -v asanamux >/dev/null; then exec asanamux$2; else tmux display-message \"asanamux missing from PATH. Install github.com/sadmachine/asanamux/cmd/asanamux@latest with go install.\"; fi"
}

key=$(tmux show-option -gqv @asanamux-key)
bind "${key:-a}" ""
next=$(tmux show-option -gqv @asanamux-next-key)
if [ -n "$next" ]; then
    bind "$next" " next"
fi
