package main

import (
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"

	"gl-migrate/cmd/ui/app"
)

func main() {
	m := app.New()
	prog := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion())
	m.SetProgram(prog)
	if _, err := prog.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}
