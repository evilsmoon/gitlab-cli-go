// Package repolist implementa un selector de repositorios filtrable y reutilizable.
package repolist

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	zone "github.com/lrstanley/bubblezone"

	st "gl-migrate/cmd/ui/atoms/styles"
	"gl-migrate/internal/api"
)

// Model es el estado del widget de lista de repositorios filtrable.
type Model struct {
	input    textinput.Model
	all      []api.Project
	Filtered []api.Project
	Cursor   int
	prefix   string
}

func New() Model {
	t := textinput.New()
	t.Placeholder = "filtrar por path..."
	t.Focus()
	return Model{input: t, prefix: zone.NewPrefix()}
}

func (m *Model) SetProjects(projects []api.Project) {
	m.all = projects
	m.doFilter()
}

func (m *Model) doFilter() {
	q := strings.ToLower(m.input.Value())
	m.Filtered = m.Filtered[:0]
	for _, p := range m.all {
		if strings.Contains(strings.ToLower(p.PathWithNamespace), q) ||
			strings.Contains(strings.ToLower(p.Path), q) {
			m.Filtered = append(m.Filtered, p)
		}
	}
	if m.Cursor >= len(m.Filtered) {
		if len(m.Filtered) > 0 {
			m.Cursor = len(m.Filtered) - 1
		} else {
			m.Cursor = 0
		}
	}
}

func (m *Model) Up() {
	if m.Cursor > 0 {
		m.Cursor--
	}
}

func (m *Model) Down() {
	if m.Cursor < len(m.Filtered)-1 {
		m.Cursor++
	}
}

func (m *Model) Selected() *api.Project {
	if len(m.Filtered) == 0 {
		return nil
	}
	return &m.Filtered[m.Cursor]
}

// UpdateInput propaga mensajes al textinput y re-filtra. Debe llamarse para TODOS los msgs.
func (m *Model) UpdateInput(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	m.doFilter()
	return cmd
}

// HandleMouse mueve el cursor si el usuario hace click en un ítem.
// Devuelve el índice clickeado o -1 si ninguna zona fue alcanzada.
func (m *Model) HandleMouse(msg tea.MouseMsg) int {
	if msg.Button != tea.MouseButtonLeft || msg.Action != tea.MouseActionPress {
		return -1
	}
	maxShow := 12
	start := 0
	if m.Cursor >= maxShow {
		start = m.Cursor - maxShow + 1
	}
	end := start + maxShow
	if end > len(m.Filtered) {
		end = len(m.Filtered)
	}
	for i := start; i < end; i++ {
		id := m.prefix + "rl-" + strconv.Itoa(i)
		if zone.Get(id).InBounds(msg) {
			m.Cursor = i
			return i
		}
	}
	return -1
}

// View renderiza el widget. height controla cuántas filas mostrar.
func (m Model) View(title string, height int) string {
	var b strings.Builder

	total := len(m.all)
	shown := len(m.Filtered)
	header := fmt.Sprintf("  %s   •   %d/%d repos", title, shown, total)
	b.WriteString(st.Subtitle.Render(header) + "\n")
	b.WriteString(st.Dim.Render("  ─────────────────────────────────────────") + "\n")
	b.WriteString("  " + m.input.View() + "\n\n")

	if shown == 0 {
		b.WriteString(st.Dim.Render("  Sin resultados para \""+m.input.Value()+"\"") + "\n")
	} else {
		maxShow := height - 8
		if maxShow < 4 {
			maxShow = 4
		}
		start := 0
		if m.Cursor >= maxShow {
			start = m.Cursor - maxShow + 1
		}
		end := start + maxShow
		if end > shown {
			end = shown
		}
		for i, p := range m.Filtered[start:end] {
			idx := start + i
			cur := "  "
			if idx == m.Cursor {
				cur = st.Selected.Render("▶ ")
			}
			row := fmt.Sprintf("%s%-45s %s", cur, p.Path, st.Dim.Render(fmt.Sprintf("ID:%d", p.ID)))
			b.WriteString(zone.Mark(m.prefix+"rl-"+strconv.Itoa(idx), row) + "\n")
		}
	}

	b.WriteString("\n" + st.Dim.Render("  ↑↓/jk navegar    Enter seleccionar    Esc volver"))
	return b.String()
}
