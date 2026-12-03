package main

import (
	"flag"
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"
)

func main() {
	debug := flag.Bool("debug", false, "enable HTTP debug logging to vtop-debug.log")
	flag.Parse()

	cfg := loadConfig()

	// Allow env var overrides
	if u := os.Getenv("VTOP_USER"); u != "" {
		cfg.Username = u
	}
	if p := os.Getenv("VTOP_PASS"); p != "" {
		cfg.Password = p
	}
	if cfg.PollMs == 0 {
		cfg.PollMs = 500
	}

	var logFile *os.File
	if *debug || cfg.DebugLog {
		logFile = newDebugLogger()
		if logFile != nil {
			defer logFile.Close()
		}
	}

	m := initialModel(cfg, *debug || cfg.DebugLog)
	p := tea.NewProgram(m, tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
