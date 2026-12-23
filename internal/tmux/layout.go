package tmux

import (
	"context"
	"slices"
	"strings"
)

const layoutOption = "@asanamux-layout-"

// layoutAndPanes reads one layout and the current pane IDs in index order.
// The tmux P format iterates by ID instead, which can reverse nested splits.
func (c Client) layoutAndPanes(ctx context.Context, side string, cmd ...string) (string, []string, error) {
	out, err := c.tmux(ctx, nil, append(cmd, ";", "list-panes", "-t", side, "-F", "#{pane_id}")...)
	if err != nil {
		return "", nil, err
	}
	layout, panes, _ := strings.Cut(strings.TrimSpace(out), "\n")
	return layout, strings.Fields(panes), nil
}

// SaveLayout records tmux's native layout and pane order on the sidebar,
// which survives both summary replacement and sidebar reloads.
func (c Client) SaveLayout(ctx context.Context, side, work, ticket string) error {
	layout, panes, err := c.layoutAndPanes(ctx, side, "display-message", "-p", "-t", side, "#{window_layout}")
	if err != nil || !slices.Contains(panes, work) {
		return err
	}
	return c.SetOptions(ctx, Option{
		Flags: "-p", Target: side, Name: layoutOption + ticket,
		Value: work + " " + strings.Join(panes, " ") + "|" + layout,
	})
}

// RestoreLayout applies the saved geometry only when the same panes returned.
// select-layout assigns cells by pane order, ignoring the IDs in the layout.
// Since tmux 3.8 it also activates the pane that was active when the layout
// was saved, so the sidebar takes the focus afterwards.
func (c Client) RestoreLayout(ctx context.Context, side, work, ticket string) error {
	saved, have, err := c.layoutAndPanes(ctx, side, "show-options", "-pqv", "-t", side, layoutOption+ticket)
	if err != nil {
		return err
	}
	order, layout, ok := strings.Cut(saved, "|")
	if !ok || layout == "" {
		return nil
	}
	want := strings.Fields(order)
	if len(want) != len(have)+1 || len(have) < 2 {
		return nil
	}
	old := want[0]
	want = want[1:]
	var args []string
	for i, pane := range want {
		if pane == old {
			pane = work
		}
		j := slices.Index(have[i:], pane)
		if j < 0 {
			return nil
		}
		if j > 0 {
			args = append(args, "swap-pane", "-d", "-s", pane, "-t", have[i], ";")
			have[i], have[i+j] = have[i+j], have[i]
		}
	}
	args = append(args, "select-layout", "-t", side, layout, ";", "select-pane", "-t", side)
	_, err = c.tmux(ctx, nil, args...)
	return err
}
