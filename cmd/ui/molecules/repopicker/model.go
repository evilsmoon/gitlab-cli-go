// Package repopicker implementa un selector de repositorio reutilizable.
//
// Flujo: stepServer → stepLoadGroups → stepSelectGroup → stepLoadRepos → stepSelectRepo
//
// Emite PickedMsg cuando el usuario confirma un repositorio, o CancelMsg si presiona
// ESC desde la primera pantalla (selección de servidor).
package repopicker

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	zone "github.com/lrstanley/bubblezone"

	st "gl-migrate/cmd/ui/atoms/styles"
	"gl-migrate/cmd/ui/molecules/autocomplete"
	"gl-migrate/cmd/ui/molecules/repolist"
	"gl-migrate/internal/api"
)

// PickedMsg es emitido cuando el usuario selecciona un repositorio.
type PickedMsg struct {
	Repo      *api.Project
	ServerURL string
	Client    *api.Client
}

// CancelMsg es emitido cuando el usuario presiona ESC en la pantalla inicial.
type CancelMsg struct{}

// Config contiene las dependencias necesarias para el picker.
type Config struct {
	OriginClient  *api.Client
	DestClient    *api.Client
	OriginURL     string
	DestURL       string
	DefaultServer int    // 0 = origin, 1 = dest
	ZonePrefix    string // prefijo único para zonas de mouse
}

type localStep int

const (
	stepServer localStep = iota
	stepLoadGroups
	stepSelectGroup
	stepLoadRepos
	stepSelectRepo
)

// mensajes internos
type groupsLoadedMsg struct {
	groups []api.Group
	err    error
}
type reposLoadedMsg struct {
	projects []api.Project
	err      error
}

// Model es el estado del picker de repositorios.
type Model struct {
	step    localStep
	cfg     Config
	server  int
	ac      autocomplete.Model
	rl      repolist.Model
	group   *api.Group
	spinner spinner.Model
	height  int
}

// New crea un nuevo picker de repositorios.
func New(cfg Config) Model {
	s := spinner.New()
	s.Spinner = spinner.Dot
	if cfg.ZonePrefix == "" {
		cfg.ZonePrefix = zone.NewPrefix()
	}
	return Model{
		step:    stepServer,
		cfg:     cfg,
		server:  cfg.DefaultServer,
		ac:      autocomplete.New(),
		rl:      repolist.New(),
		spinner: s,
	}
}

func (m Model) Init() tea.Cmd { return nil }

func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	// Propagar TODOS los mensajes al input activo (cursor blink + typing)
	var inputCmd tea.Cmd
	switch m.step {
	case stepSelectGroup:
		inputCmd = m.ac.UpdateInput(msg)
	case stepSelectRepo:
		inputCmd = m.rl.UpdateInput(msg)
	}

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.height = msg.Height
		return m, inputCmd

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, tea.Batch(inputCmd, cmd)

	case groupsLoadedMsg:
		if msg.err != nil {
			return m, nil
		}
		m.ac = autocomplete.New()
		m.ac.SetGroups(msg.groups)
		m.step = stepSelectGroup
		return m, textinput.Blink

	case reposLoadedMsg:
		if msg.err != nil {
			return m, nil
		}
		m.rl = repolist.New()
		m.rl.SetProjects(msg.projects)
		m.step = stepSelectRepo
		return m, textinput.Blink

	case tea.MouseMsg:
		return m.handleMouse(msg)

	case tea.KeyMsg:
		m2, keyCmd := m.handleKey(msg)
		return m2, tea.Batch(inputCmd, keyCmd)
	}

	return m, inputCmd
}

func (m Model) handleKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	k := msg.String()
	switch m.step {
	case stepServer:
		switch k {
		case "up", "k":
			if m.server > 0 {
				m.server--
			}
		case "down", "j":
			if m.server < 1 {
				m.server++
			}
		case "esc":
			return m, emit(CancelMsg{})
		case "enter":
			m.step = stepLoadGroups
			return m, tea.Batch(m.spinner.Tick, m.cmdLoadGroups())
		}

	case stepSelectGroup:
		switch k {
		case "up":
			m.ac.Up()
		case "down":
			m.ac.Down()
		case "esc":
			m.step = stepServer
		case "enter":
			g := m.ac.Selected()
			if g == nil {
				return m, nil
			}
			m.group = g
			m.step = stepLoadRepos
			return m, tea.Batch(m.spinner.Tick, m.cmdLoadRepos())
		}

	case stepSelectRepo:
		switch k {
		case "up", "k":
			m.rl.Up()
		case "down", "j":
			m.rl.Down()
		case "esc":
			m.step = stepSelectGroup
			return m, textinput.Blink
		case "enter":
			p := m.rl.Selected()
			if p == nil {
				return m, nil
			}
			return m, emit(PickedMsg{
				Repo:      p,
				ServerURL: m.serverURL(),
				Client:    m.activeClient(),
			})
		}
	}
	return m, nil
}

func (m Model) handleMouse(msg tea.MouseMsg) (Model, tea.Cmd) {
	if msg.Button != tea.MouseButtonLeft || msg.Action != tea.MouseActionPress {
		return m, nil
	}
	pfx := m.cfg.ZonePrefix
	switch m.step {
	case stepServer:
		for i := 0; i < 2; i++ {
			if zone.Get(fmt.Sprintf("%ssrv-%d", pfx, i)).InBounds(msg) {
				m.server = i
				return m, nil
			}
		}
	case stepSelectGroup:
		m.ac.HandleMouse(msg)
	case stepSelectRepo:
		m.rl.HandleMouse(msg)
	}
	return m, nil
}

// View renderiza el picker. title se muestra como subtítulo.
func (m Model) View(title string) string {
	var b strings.Builder
	pfx := m.cfg.ZonePrefix
	switch m.step {
	case stepServer:
		b.WriteString(st.Subtitle.Render("  "+title+" — servidor") + "\n\n")
		servers := []string{
			fmt.Sprintf("Origen   %s", st.Dim.Render(m.cfg.OriginURL)),
			fmt.Sprintf("Destino  %s", st.Dim.Render(m.cfg.DestURL)),
		}
		for i, s := range servers {
			cur := "  "
			if i == m.server {
				cur = st.Selected.Render("▶ ")
			}
			b.WriteString(zone.Mark(fmt.Sprintf("%ssrv-%d", pfx, i), cur+s) + "\n")
		}
		b.WriteString("\n" + st.Dim.Render("  ↑↓ navegar    Enter continuar    Esc cancelar"))

	case stepLoadGroups:
		b.WriteString(fmt.Sprintf("  %s  Cargando grupos...\n", m.spinner.View()))

	case stepSelectGroup:
		label := m.cfg.OriginURL
		if m.server == 1 {
			label = m.cfg.DestURL
		}
		b.WriteString(m.ac.View(title+" — "+label))

	case stepLoadRepos:
		b.WriteString(fmt.Sprintf("  %s  Cargando repositorios...\n", m.spinner.View()))

	case stepSelectRepo:
		groupName := ""
		if m.group != nil {
			groupName = m.group.FullPath + " — "
		}
		b.WriteString(m.rl.View(title+" — "+groupName, m.height))
	}
	return b.String()
}

// ─── Commands ─────────────────────────────────────────────────────────────────

func (m Model) cmdLoadGroups() tea.Cmd {
	client := m.activeClient()
	return func() tea.Msg {
		groups, err := client.ListGroups()
		return groupsLoadedMsg{groups: groups, err: err}
	}
}

func (m Model) cmdLoadRepos() tea.Cmd {
	client := m.activeClient()
	groupID := m.group.ID
	return func() tea.Msg {
		projects, err := client.ListGroupProjects(groupID)
		return reposLoadedMsg{projects: projects, err: err}
	}
}

// ─── helpers ──────────────────────────────────────────────────────────────────

func (m Model) serverURL() string {
	if m.server == 1 {
		return m.cfg.DestURL
	}
	return m.cfg.OriginURL
}

func (m Model) activeClient() *api.Client {
	if m.server == 1 {
		return m.cfg.DestClient
	}
	return m.cfg.OriginClient
}

func emit(msg tea.Msg) tea.Cmd { return func() tea.Msg { return msg } }
