// Package guide muestra la guía de migración de repositorios Git
// y permite copiar una plantilla de correo lista para enviar al equipo.
package guide

import (
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	st "gl-migrate/cmd/ui/atoms/styles"
)

// DoneMsg indica al padre que debe volver al menú.
type DoneMsg struct{}

type copiedMsg struct{}

// Model es el estado de la pantalla de guía.
type Model struct {
	scroll  int
	copied  bool
	width   int
	height  int
	section int // sección activa para navegación rápida
}

func New() Model { return Model{} }

func (m Model) Init() tea.Cmd { return nil }

func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height

	case copiedMsg:
		m.copied = true

	case tea.KeyMsg:
		switch msg.String() {
		case "up", "k":
			if m.scroll > 0 {
				m.scroll--
			}
		case "down", "j":
			m.scroll++
		case "pgup":
			m.scroll -= pageSize(m.height)
			if m.scroll < 0 {
				m.scroll = 0
			}
		case "pgdown":
			m.scroll += pageSize(m.height)
		case "home", "g":
			m.scroll = 0
		case "c", "C":
			m.copied = false
			return m, cmdCopyTemplate()
		case "esc", "q", "Q":
			return m, emit(DoneMsg{})
		}
	}
	return m, nil
}

func (m Model) View(sep string) string {
	lines := guideLines()

	maxLines := pageSize(m.height)
	start := m.scroll
	if start > len(lines)-maxLines {
		start = len(lines) - maxLines
		if start < 0 {
			start = 0
		}
	}
	end := start + maxLines
	if end > len(lines) {
		end = len(lines)
	}

	var b strings.Builder
	b.WriteString(st.Subtitle.Render("  Guía: Cambio de Git Remote sin morir en el intento") + "\n")
	b.WriteString(sep + "\n")

	for _, line := range lines[start:end] {
		b.WriteString(line + "\n")
	}

	b.WriteString(sep + "\n")
	if m.copied {
		b.WriteString(st.Check.Render("  ✓ ¡Plantilla de correo copiada al portapapeles!") + "\n")
	}
	b.WriteString(st.Dim.Render("  ↑↓/jk scroll    PgUp/PgDn páginas    c copiar plantilla correo    Esc volver"))
	return b.String()
}

func pageSize(height int) int {
	p := height - 6
	if p < 5 {
		p = 5
	}
	return p
}

func cmdCopyTemplate() tea.Cmd {
	text := emailTemplate()
	return func() tea.Msg {
		cmd := exec.Command("cmd", "/c", "clip")
		cmd.Stdin = strings.NewReader(text)
		_ = cmd.Run()
		return copiedMsg{}
	}
}

func emit(msg tea.Msg) tea.Cmd { return func() tea.Msg { return msg } }
