// Package migratevars implementa la migración de variables CI/CD entre dos repositorios.
//
// Flujo interno:
//   stepPickOrigin → stepPickDest → stepLoadPreview → stepPreview → stepMigrating → stepDone
//
// Usa el componente repopicker para seleccionar origen y destino de forma independiente,
// permitiendo elegir repos de distintos grupos o servidores.
package migratevars

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"

	st "gl-migrate/cmd/ui/atoms/styles"
	"gl-migrate/cmd/ui/molecules/repopicker"
	"gl-migrate/internal/api"
	"gl-migrate/internal/store"
)

// DoneMsg indica al padre que debe volver al menú.
type DoneMsg struct{}

type localStep int

const (
	stepPickOrigin localStep = iota
	stepPickDest
	stepLoadPreview
	stepPreview
	stepMigrating
	stepDone
)

// Config contiene las dependencias inyectadas por el padre.
type Config struct {
	OriginClient *api.Client
	DestClient   *api.Client
	OriginURL    string
	DestURL      string
}

// mensajes internos
type previewLoadedMsg struct {
	vars []store.CIVariable
	err  error
}
type migrationDoneMsg struct {
	created int
	failed  int
	errors  []string
}

// Model es el estado de la pantalla de migración de variables.
type Model struct {
	step localStep
	cfg  Config

	originPicker repopicker.Model
	destPicker   repopicker.Model
	originPicked *repopicker.PickedMsg
	destPicked   *repopicker.PickedMsg

	varsToCreate []store.CIVariable
	created      int
	failed       int
	errors       []string

	spinner spinner.Model
	height  int
}

// New crea la pantalla de migración de variables.
func New(cfg Config) Model {
	s := spinner.New()
	s.Spinner = spinner.Dot
	return Model{
		step: stepPickOrigin,
		cfg:  cfg,
		originPicker: repopicker.New(repopicker.Config{
			OriginClient:  cfg.OriginClient,
			DestClient:    cfg.DestClient,
			OriginURL:     cfg.OriginURL,
			DestURL:       cfg.DestURL,
			DefaultServer: 0, // default: servidor origen
		}),
		spinner: s,
	}
}

func (m Model) Init() tea.Cmd { return nil }

func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	// Mensajes propios de migratevars (no los pasa a los pickers)
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.height = msg.Height

	case repopicker.PickedMsg:
		switch m.step {
		case stepPickOrigin:
			m.originPicked = &msg
			m.destPicker = repopicker.New(repopicker.Config{
				OriginClient:  m.cfg.OriginClient,
				DestClient:    m.cfg.DestClient,
				OriginURL:     m.cfg.OriginURL,
				DestURL:       m.cfg.DestURL,
				DefaultServer: 1, // default: servidor destino
			})
			m.step = stepPickDest
			return m, m.destPicker.Init()

		case stepPickDest:
			m.destPicked = &msg
			m.step = stepLoadPreview
			return m, tea.Batch(m.spinner.Tick, m.cmdLoadPreview())
		}
		return m, nil

	case repopicker.CancelMsg:
		switch m.step {
		case stepPickOrigin:
			return m, emit(DoneMsg{})
		case stepPickDest:
			// Volver a elegir origen
			m.originPicked = nil
			m.step = stepPickOrigin
		}
		return m, nil

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case previewLoadedMsg:
		if msg.err != nil {
			return m, nil
		}
		m.varsToCreate = msg.vars
		m.step = stepPreview
		return m, nil

	case migrationDoneMsg:
		m.created = msg.created
		m.failed = msg.failed
		m.errors = msg.errors
		m.step = stepDone
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)
	}

	// Delegar al picker activo
	switch m.step {
	case stepPickOrigin:
		var cmd tea.Cmd
		m.originPicker, cmd = m.originPicker.Update(msg)
		return m, cmd
	case stepPickDest:
		var cmd tea.Cmd
		m.destPicker, cmd = m.destPicker.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m Model) handleKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	k := msg.String()
	switch m.step {
	case stepPickOrigin:
		var cmd tea.Cmd
		m.originPicker, cmd = m.originPicker.Update(msg)
		return m, cmd

	case stepPickDest:
		var cmd tea.Cmd
		m.destPicker, cmd = m.destPicker.Update(msg)
		return m, cmd

	case stepPreview:
		switch strings.ToLower(k) {
		case "enter", "s", "y":
			if len(m.varsToCreate) == 0 {
				m.step = stepPickOrigin
				return m, nil
			}
			m.step = stepMigrating
			return m, tea.Batch(m.spinner.Tick, m.cmdApplyMigration())
		case "esc", "n":
			m.step = stepPickOrigin
		}

	case stepDone:
		if k == "enter" || k == "esc" {
			return m, emit(DoneMsg{})
		}
	}
	return m, nil
}

// View renderiza la pantalla actual.
func (m Model) View(sep string) string {
	var b strings.Builder

	switch m.step {
	case stepPickOrigin:
		b.WriteString(m.originPicker.View("Repositorio ORIGEN"))

	case stepPickDest:
		if m.originPicked != nil {
			b.WriteString(st.Dim.Render(fmt.Sprintf("  Origen: %s  (%s)\n\n",
				m.originPicked.Repo.PathWithNamespace, m.originPicked.ServerURL)))
		}
		b.WriteString(m.destPicker.View("Repositorio DESTINO"))

	case stepLoadPreview:
		b.WriteString(fmt.Sprintf("  %s  Cargando variables...\n", m.spinner.View()))

	case stepPreview:
		originPath, destPath := "", ""
		if m.originPicked != nil {
			originPath = m.originPicked.Repo.PathWithNamespace
		}
		if m.destPicked != nil {
			destPath = m.destPicked.Repo.PathWithNamespace
		}
		b.WriteString(st.Subtitle.Render(fmt.Sprintf("  ⟳ Vista previa — %s  →  %s", originPath, destPath)) + "\n")
		b.WriteString(sep + "\n\n")
		total := len(m.varsToCreate)
		if total == 0 {
			b.WriteString(st.Check.Render("  ✓ Sin variables nuevas para copiar") + "\n\n")
			b.WriteString(st.Dim.Render("  Esc volver"))
		} else {
			b.WriteString(st.Check.Render(fmt.Sprintf("  ✚ CREAR (%d variables):\n", total)))
			for _, v := range m.varsToCreate {
				b.WriteString(fmt.Sprintf("    %-30s  [%s]\n", st.Menu.Render(v.Key), v.EnvironmentScope))
			}
			b.WriteString("\n" + sep + "\n")
			b.WriteString(st.Check.Render(fmt.Sprintf("  %d variable(s) serán copiadas\n\n", total)))
			b.WriteString("  " + st.Check.Render("[Enter/s]") + " migrar ahora    " + st.Dim.Render("[n/Esc]") + " cancelar")
		}

	case stepMigrating:
		b.WriteString(fmt.Sprintf("  %s  Migrando variables...\n", m.spinner.View()))

	case stepDone:
		b.WriteString(st.Subtitle.Render("  ⟳ Resultado de migración") + "\n\n")
		if m.originPicked != nil && m.destPicked != nil {
			b.WriteString(st.Dim.Render(fmt.Sprintf("  %s  →  %s\n\n",
				m.originPicked.Repo.PathWithNamespace, m.destPicked.Repo.PathWithNamespace)))
		}
		b.WriteString(st.Check.Render(fmt.Sprintf("  ✚ Creadas: %d", m.created)) + "\n")
		if m.failed > 0 {
			b.WriteString(st.Err.Render(fmt.Sprintf("  ✖ Fallidas: %d", m.failed)) + "\n")
		}
		if len(m.errors) > 0 {
			b.WriteString("\n" + st.Err.Render("  Errores:") + "\n")
			for _, e := range m.errors {
				b.WriteString("    " + st.Err.Render("• "+e) + "\n")
			}
		} else if m.failed == 0 {
			b.WriteString("\n" + st.Check.Render("  ✅ Migración completada sin errores") + "\n")
		}
		b.WriteString("\n" + st.Dim.Render("  Enter / Esc para volver"))
	}

	return b.String()
}

func emit(msg tea.Msg) tea.Cmd { return func() tea.Msg { return msg } }
