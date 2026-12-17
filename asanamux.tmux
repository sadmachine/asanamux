#!/bin/sh
set -eu

key=$(tmux show-option -gqv @asanamux-key)
tmux bind-key -T prefix -- "${key:-a}" run-shell -b \
    'if command -v asanamux >/dev/null; then exec asanamux; else tmux display-message "asanamux missing from PATH. Install github.com/sadmachine/asanamux/cmd/asanamux@latest with go install."; fi'
