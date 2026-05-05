// Package autocomplete implementa un widget de búsqueda filtrable para grupos GitLab.
package autocomplete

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

// Model es el estado del widget autocomplete.
type Model struct {
	input     textinput.Model
	allGroups []api.Group
	Filtered  []api.Group
	Cursor    int
	prefix    string
}

func New() Model {
	t := textinput.New()
	t.Placeholder = "filtrar..."
	t.Focus()
	return Model{input: t, prefix: zone.NewPrefix()}
}

func (a *Model) SetGroups(groups []api.Group) {
	a.allGroups = groups
	a.doFilter()
}

func (a *Model) doFilter() {
	q := strings.ToLower(a.input.Value())
	a.Filtered = a.Filtered[:0]
	for _, g := range a.allGroups {
		if strings.Contains(strings.ToLower(g.FullPath), q) {
			a.Filtered = append(a.Filtered, g)
		}
	}
	if a.Cursor >= len(a.Filtered) {
		if len(a.Filtered) > 0 {
			a.Cursor = len(a.Filtered) - 1
		} else {
			a.Cursor = 0
		}
	}
}

func (a *Model) Up() {
	if a.Cursor > 0 {
		a.Cursor--
	}
}

func (a *Model) Down() {
	if a.Cursor < len(a.Filtered)-1 {
		a.Cursor++
	}
}

func (a *Model) Selected() *api.Group {
	if len(a.Filtered) == 0 {
		return nil
	}
	return &a.Filtered[a.Cursor]
}

// UpdateInput propaga mensajes al textinput interno y re-filtra.
func (a *Model) UpdateInput(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	a.input, cmd = a.input.Update(msg)
	a.doFilter()
	return cmd
}

// HandleMouse mueve el cursor si el usuario hace clic sobre un ítem de la lista.
// Devuelve el índice absoluto clickeado o -1 si ninguna zona fue alcanzada.
func (a *Model) HandleMouse(msg tea.MouseMsg) int {
	if msg.Button != tea.MouseButtonLeft || msg.Action != tea.MouseActionPress {
		return -1
	}
	maxShow := 12
	start := 0
	if a.Cursor >= maxShow {
		start = a.Cursor - maxShow + 1
	}
	end := start + maxShow
	if end > len(a.Filtered) {
		end = len(a.Filtered)
	}
	for i := start; i < end; i++ {
		id := a.prefix + "ac-" + strconv.Itoa(i)
		if zone.Get(id).InBounds(msg) {
			a.Cursor = i
			return i
		}
	}
	return -1
}

func (a Model) View(title string) string {
	var b strings.Builder
	b.WriteString(st.Subtitle.Render("  "+title) + "\n")
	b.WriteString(st.Dim.Render("  ─────────────────────────────────────────") + "\n")
	b.WriteString("  " + a.input.View() + "\n\n")

	maxShow := 12
	start := 0
	if a.Cursor >= maxShow {
		start = a.Cursor - maxShow + 1
	}
	end := start + maxShow
	if end > len(a.Filtered) {
		end = len(a.Filtered)
	}
	for i, g := range a.Filtered[start:end] {
		idx := start + i
		cur := "  "
		if idx == a.Cursor {
			cur = st.Selected.Render("▶ ")
		}
		row := fmt.Sprintf("%s%s", cur, g.FullPath)
		b.WriteString(zone.Mark(a.prefix+"ac-"+strconv.Itoa(idx), row) + "\n")
	}
	b.WriteString(fmt.Sprintf("\n  %s\n", st.Dim.Render(fmt.Sprintf("%d grupo(s)", len(a.Filtered)))))
	b.WriteString(st.Dim.Render("  ↑↓ navegar    Enter seleccionar    Esc volver"))
	return b.String()
}
