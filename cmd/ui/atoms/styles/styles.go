// Package styles define la paleta Kanagawa Wave usada en toda la TUI.
package styles

import "github.com/charmbracelet/lipgloss"

var (
	Title     = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#7E9CD8"))
	Selected  = lipgloss.NewStyle().Foreground(lipgloss.Color("#D27E99")).Bold(true)
	Highlight = lipgloss.NewStyle().Background(lipgloss.Color("#2D4F67")).Foreground(lipgloss.Color("#DCD7BA"))
	Check     = lipgloss.NewStyle().Foreground(lipgloss.Color("#98BB6C"))
	Warn      = lipgloss.NewStyle().Foreground(lipgloss.Color("#FFA066"))
	Err       = lipgloss.NewStyle().Foreground(lipgloss.Color("#C34043"))
	Dim       = lipgloss.NewStyle().Foreground(lipgloss.Color("#727169"))
	Subtitle  = lipgloss.NewStyle().Foreground(lipgloss.Color("#957FB8"))
	Menu      = lipgloss.NewStyle().Foreground(lipgloss.Color("#E6C384"))
	Accent    = lipgloss.NewStyle().Foreground(lipgloss.Color("#6A9589"))
	ActiveTab = lipgloss.NewStyle().Foreground(lipgloss.Color("#7E9CD8")).Bold(true).Underline(true)
	InfoKey   = lipgloss.NewStyle().Foreground(lipgloss.Color("#957FB8"))
	Tag       = lipgloss.NewStyle().Foreground(lipgloss.Color("#DCD7BA")).Background(lipgloss.Color("#2D4F67")).Padding(0, 1)
)
