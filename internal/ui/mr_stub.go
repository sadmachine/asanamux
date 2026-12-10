package ui

import "github.com/sadmachine/asanamate/packages/asanamux/internal/config"

func (m *Model) openMRDialog(ticketID string, _ config.Step) {
	m.status = "merge requests: coming next"
	_ = ticketID
}
