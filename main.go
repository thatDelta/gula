package main

import (
	"fmt"
	"os"
	"strconv"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func main() {
	// Base poll interval in seconds (default 10). Faster means more load on a shared campus server.
	secs := 10.0
	if v := os.Getenv("GULA_INTERVAL"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f >= 3 {
			secs = f
		}
	}
	p := tea.NewProgram(newModel(time.Duration(secs*float64(time.Second))), tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	if len(summaries) > 0 {
		fmt.Println("\nGula — bought this run (go pick these up):")
		for _, s := range summaries {
			fmt.Println("  •", s)
		}
	}
}
