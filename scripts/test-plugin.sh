#!/bin/sh
set -eu

dir=$(mktemp -d)
trap 'tmux -S "$dir/socket" kill-server 2>/dev/null || true; rm -rf "$dir"' EXIT
unset TMUX TMUX_PANE
tmux -S "$dir/socket" -f /dev/null new-session -d -s test
export TMUX="$dir/socket,0,0"
./asanamux.tmux
tmux list-keys -T prefix a | grep -F 'exec asanamux'
tmux set-option -g @asanamux-key M-x
./asanamux.tmux
tmux list-keys -T prefix M-x | grep -F 'exec asanamux'
if tmux list-keys -T prefix | grep -qF 'asanamux next'; then exit 1; fi
tmux set-option -g @asanamux-next-key N
./asanamux.tmux
tmux list-keys -T prefix N | grep -F 'exec asanamux next'
