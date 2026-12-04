package tui

import (
	tea "github.com/charmbracelet/bubbletea"

	. "github.com/thatDelta/hayha-ffcs/internal/vtop"
)

// Run starts the guided TUI (vtop.TUIFunc).
func Run(cfg Config, c *Client, logs *LogBuf, demo bool) error {
	_, err := tea.NewProgram(initialModel(cfg, c, logs, demo), tea.WithAltScreen()).Run()
	return err
}
