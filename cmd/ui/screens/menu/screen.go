// Package menu implementa la pantalla principal de navegación.
package menu

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	zone "github.com/lrstanley/bubblezone"

	st "gl-migrate/cmd/ui/atoms/styles"
)

// ActionMsg es enviado al padre cuando el usuario selecciona una opción.
type ActionMsg struct{ Action int }

// Model es el estado de la pantalla de menú.
type Model struct {
	cursor int
}

func New() Model { return Model{} }

func (m Model) Init() tea.Cmd { return nil }

func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.MouseMsg:
		if msg.Button == tea.MouseButtonLeft && msg.Action == tea.MouseActionPress {
			for i := 0; i < len(menuOpts); i++ {
				if zone.Get(fmt.Sprintf("menu-%d", i)).InBounds(msg) {
					m.cursor = i
					return m, emit(ActionMsg{Action: i})
				}
			}
		}

	case tea.KeyMsg:
		switch msg.String() {
		case "up", "k":
			if m.cursor > 0 {
				m.cursor--
			}
		case "down", "j":
			if m.cursor < len(menuOpts)-1 {
				m.cursor++
			}
		case "1":
			return m, emit(ActionMsg{Action: 0})
		case "2":
			return m, emit(ActionMsg{Action: 1})
		case "3":
			return m, emit(ActionMsg{Action: 2})
		case "4":
			return m, emit(ActionMsg{Action: 3})
		case "5":
			return m, emit(ActionMsg{Action: 4}) // cleanup
		case "c", "C":
			return m, emit(ActionMsg{Action: 5}) // configuración
		case "q", "Q":
			return m, emit(ActionMsg{Action: 6}) // quit
		case "enter":
			return m, emit(ActionMsg{Action: m.cursor})
		}
	}
	return m, nil
}

var menuOpts = []struct{ key, icon, label, desc string }{
	{"1", "⇄", "Migrar repositorios", "Clonar repos de origen a destino con renombrado automático"},
	{"2", "⚙", "Configurar repositorio", "Ver info, ambientes, variables CI/CD y eliminar proyecto"},
	{"3", "⊞", "Variables CI/CD", "Gestionar variables por proyecto almacenadas en SQLite"},
	{"4", "⟳", "Migrar Variables CI/CD", "Copiar variables de un repositorio origen a destino"},
	{"5", "🔧", "Limpiar/Renombrar repos", "Buscar y renombrar repositorios con nombres incorrectos (BackMS → Back, etc)"},
	{"c", "✎", "Cambiar configuración", "Actualizar URLs y tokens de conexión"},
}

func (m Model) View(sep string) string {
	var b strings.Builder
	b.WriteString(st.Subtitle.Render("  Selecciona una opción") + "\n\n")
	for i, o := range menuOpts {
		key := st.Menu.Render(" " + o.key + " ")
		icon := st.Accent.Render(o.icon)
		var label string
		if i == m.cursor {
			label = st.Selected.Render(o.label)
		} else {
			label = o.label
		}
		row := fmt.Sprintf("%s %s %s", key, icon, label)
		b.WriteString(zone.Mark(fmt.Sprintf("menu-%d", i), row) + "\n")
		b.WriteString("       " + st.Dim.Render(o.desc) + "\n\n")
	}
	b.WriteString(sep + "\n")
	b.WriteString(st.Dim.Render("  ↑↓ / 1-5 navegar    c configuración    q salir"))
	return b.String()
}

func emit(msg tea.Msg) tea.Cmd { return func() tea.Msg { return msg } }
