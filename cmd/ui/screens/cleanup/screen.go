// Package cleanup implementa la búsqueda y renombrado de repositorios con
// nombres incorrectos (ej: BackMS* → Back*, FrontMF* → Front*).
package cleanup

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	st "gl-migrate/cmd/ui/atoms/styles"
	"gl-migrate/cmd/ui/molecules/autocomplete"
	"gl-migrate/internal/api"
)

type localStep int

const (
	stepSelectServer localStep = iota
	stepLoadGroups
	stepSelectGroup
	stepSelectPatterns
	stepSearching
	stepShowCandidates
	stepConfirm
	stepRenaming
	stepDone
)

type Config struct {
	OriginClient *api.Client
	DestClient   *api.Client
	OriginURL    string
	DestURL      string
}

type badRepoName struct {
	Project    api.Project
	CurrentName string
	NewName    string
	CurrentPath string
	NewPath    string
	Selected   bool
}

type DoneMsg struct{}

type groupsLoadedMsg struct {
	groups []api.Group
	err    error
}

type searchDoneMsg struct {
	candidates []badRepoName
	err        error
}

type renameDoneMsg struct {
	renamed int
	errors  []string
}

type Model struct {
	step        localStep
	cfg         Config
	serverChoice int
	originAC    autocomplete.Model
	selectedGroup *api.Group

	// Opciones de búsqueda
	findBackMS    bool
	findFrontMF   bool

	// Candidatos encontrados
	candidates    []badRepoName
	cursor        int

	// Resultados
	renamedCount  int
	renameErrors  []string

	spinner       spinner.Model
	height        int
}

func New(cfg Config) Model {
	s := spinner.New()
	s.Spinner = spinner.Dot
	return Model{
		step:         stepSelectServer,
		cfg:          cfg,
		originAC:     autocomplete.New(),
		spinner:      s,
		findBackMS:   true,
		findFrontMF:  false,
	}
}

func (m Model) Init() tea.Cmd {
	return nil
}

func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	var inputCmd tea.Cmd
	switch m.step {
	case stepSelectGroup:
		inputCmd = m.originAC.UpdateInput(msg)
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
		m.originAC = autocomplete.New()
		m.originAC.SetGroups(msg.groups)
		m.step = stepSelectGroup
		return m, textinput.Blink

	case searchDoneMsg:
		if msg.err != nil {
			return m, nil
		}
		m.candidates = msg.candidates
		m.cursor = 0
		m.step = stepShowCandidates
		return m, nil

	case renameDoneMsg:
		m.renamedCount = msg.renamed
		m.renameErrors = msg.errors
		m.step = stepDone
		return m, nil

	case tea.KeyMsg:
		m2, keyCmd := m.handleKey(msg)
		return m2, tea.Batch(inputCmd, keyCmd)
	}

	return m, inputCmd
}

func (m Model) handleKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	k := msg.String()

	switch m.step {
	case stepSelectServer:
		switch k {
		case "up", "k":
			if m.serverChoice > 0 {
				m.serverChoice--
			}
		case "down", "j":
			if m.serverChoice < 1 {
				m.serverChoice++
			}
		case "esc":
			return m, emit(DoneMsg{})
		case "enter":
			m.step = stepLoadGroups
			return m, tea.Batch(m.spinner.Tick, m.cmdLoadGroups())
		}

	case stepSelectGroup:
		switch k {
		case "up":
			m.originAC.Up()
		case "down":
			m.originAC.Down()
		case "esc":
			m.step = stepSelectServer
		case "enter":
			g := m.originAC.Selected()
			if g == nil {
				return m, nil
			}
			m.selectedGroup = g
			m.step = stepSelectPatterns
		}

	case stepSelectPatterns:
		switch k {
		case "up", "k":
			// toggle between options
			m.findBackMS = !m.findBackMS
		case "down", "j":
			// toggle between options
			m.findFrontMF = !m.findFrontMF
		case " ":
			if m.findBackMS {
				m.findBackMS = false
			} else if !m.findFrontMF {
				m.findFrontMF = true
			} else {
				m.findBackMS = true
				m.findFrontMF = false
			}
		case "esc":
			m.step = stepSelectGroup
			return m, textinput.Blink
		case "enter":
			if !m.findBackMS && !m.findFrontMF {
				return m, nil
			}
			m.step = stepSearching
			return m, tea.Batch(m.spinner.Tick, m.cmdSearch())
		}

	case stepShowCandidates:
		switch k {
		case "up", "k":
			if m.cursor > 0 {
				m.cursor--
			}
		case "down", "j":
			if m.cursor < len(m.candidates)-1 {
				m.cursor++
			}
		case " ":
			if m.cursor < len(m.candidates) {
				m.candidates[m.cursor].Selected = !m.candidates[m.cursor].Selected
			}
		case "a":
			allSel := true
			for _, c := range m.candidates {
				if !c.Selected {
					allSel = false
					break
				}
			}
			for i := range m.candidates {
				m.candidates[i].Selected = !allSel
			}
		case "esc":
			m.step = stepSelectPatterns
		case "enter":
			selected := 0
			for _, c := range m.candidates {
				if c.Selected {
					selected++
				}
			}
			if selected == 0 {
				return m, nil
			}
			m.step = stepConfirm
		}

	case stepConfirm:
		switch strings.ToLower(k) {
		case "s", "y", "enter":
			m.step = stepRenaming
			return m, tea.Batch(m.spinner.Tick, m.cmdRename())
		case "n", "esc":
			m.step = stepShowCandidates
		}

	case stepDone:
		if k == "enter" || k == "esc" {
			return m, emit(DoneMsg{})
		}
	}

	return m, nil
}

func (m Model) View(sep string) string {
	var b strings.Builder

	switch m.step {
	case stepSelectServer:
		b.WriteString(st.Subtitle.Render("  Selecciona servidor") + "\n\n")
		servers := []string{
			fmt.Sprintf("Origen   %s", st.Dim.Render(m.cfg.OriginURL)),
			fmt.Sprintf("Destino  %s", st.Dim.Render(m.cfg.DestURL)),
		}
		for i, s := range servers {
			cur := "  "
			if i == m.serverChoice {
				cur = st.Selected.Render("▶ ")
			}
			b.WriteString(cur + s + "\n")
		}
		b.WriteString("\n" + st.Dim.Render("  ↑↓ navegar    Enter continuar    Esc volver"))

	case stepLoadGroups:
		b.WriteString(fmt.Sprintf("  %s  Cargando grupos...\n", m.spinner.View()))

	case stepSelectGroup:
		b.WriteString(st.Subtitle.Render("  Selecciona grupo de búsqueda") + "\n")
		b.WriteString(m.originAC.View(""))

	case stepSelectPatterns:
		b.WriteString(st.Subtitle.Render("  ¿Qué patrones buscar?") + "\n\n")
		patterns := []struct {
			on    bool
			label string
		}{
			{m.findBackMS, "BackMS* → Back*  (ej: BackMSAuth → BackAuth)"},
			{m.findFrontMF, "FrontMF* → Front*  (ej: FrontMFPortal → FrontPortal)"},
		}
		for i, p := range patterns {
			cur := "  "
			if i == 0 && !m.findBackMS || i == 1 && !m.findFrontMF {
				cur = st.Selected.Render("▶ ")
			}
			chk := st.Dim.Render("[ ]")
			if p.on {
				chk = st.Check.Render("[✓]")
			}
			b.WriteString(fmt.Sprintf("%s%s %s\n", cur, chk, p.label))
		}
		b.WriteString("\n" + st.Dim.Render("  ↑↓ navegar    Espacio toggle    Enter buscar    Esc volver"))

	case stepSearching:
		b.WriteString(fmt.Sprintf("  %s  Buscando repositorios...\n", m.spinner.View()))

	case stepShowCandidates:
		selected := 0
		for _, c := range m.candidates {
			if c.Selected {
				selected++
			}
		}
		b.WriteString(st.Subtitle.Render(fmt.Sprintf("  Encontrados %d repositorios   •   %d seleccionados", len(m.candidates), selected)) + "\n\n")

		if len(m.candidates) == 0 {
			b.WriteString(st.Check.Render("  ✓ Sin problemas encontrados\n"))
		} else {
			for i, c := range m.candidates {
				cur := "  "
				if i == m.cursor {
					cur = st.Selected.Render("▶ ")
				}
				chk := st.Dim.Render("[ ]")
				if c.Selected {
					chk = st.Check.Render("[✓]")
				}
				b.WriteString(fmt.Sprintf("%s%s  %s → %s\n", cur, chk, c.CurrentName, c.NewName))
				b.WriteString(st.Dim.Render(fmt.Sprintf("        path: %s → %s\n", c.CurrentPath, c.NewPath)))
			}
		}
		b.WriteString("\n" + st.Dim.Render("  ↑↓ navegar    Espacio marcar    a todo/nada    Enter proceder    Esc volver"))

	case stepConfirm:
		selected := 0
		for _, c := range m.candidates {
			if c.Selected {
				selected++
			}
		}
		b.WriteString(st.Err.Render(fmt.Sprintf("  ⚠️  Se renombrarán %d repositorio(s)", selected)) + "\n\n")
		for _, c := range m.candidates {
			if c.Selected {
				b.WriteString(fmt.Sprintf("  • %s → %s\n", st.Menu.Render(c.CurrentName), st.Check.Render(c.NewName)))
			}
		}
		b.WriteString("\n" + st.Warn.Render("  Esta acción es irreversible.") + "\n\n")
		b.WriteString("  " + st.Check.Render("[s]") + " confirmar    " + st.Dim.Render("[n/Esc]") + " cancelar")

	case stepRenaming:
		b.WriteString(fmt.Sprintf("  %s  Renombrando...\n", m.spinner.View()))

	case stepDone:
		b.WriteString(st.Check.Render(fmt.Sprintf("  ✅ Completado: %d renombrados", m.renamedCount)) + "\n\n")
		if len(m.renameErrors) > 0 {
			for _, e := range m.renameErrors {
				b.WriteString(st.Err.Render("  ❌ "+e) + "\n")
			}
		}
		b.WriteString("\n" + st.Dim.Render("  Enter / Esc volver"))
	}

	return b.String()
}

func emit(msg tea.Msg) tea.Cmd { return func() tea.Msg { return msg } }

func cleanupName(name string) string {
	lower := strings.ToLower(name)
	if strings.HasPrefix(lower, "backms") {
		return "Back" + name[6:]
	}
	if strings.HasPrefix(lower, "frontmf") {
		return "Front" + name[7:]
	}
	return name
}

func (m Model) cmdLoadGroups() tea.Cmd {
	client := m.cfg.OriginClient
	if m.serverChoice == 1 {
		client = m.cfg.DestClient
	}
	return func() tea.Msg {
		groups, err := client.ListGroups()
		return groupsLoadedMsg{groups: groups, err: err}
	}
}

func (m Model) cmdSearch() tea.Cmd {
	client := m.cfg.OriginClient
	if m.serverChoice == 1 {
		client = m.cfg.DestClient
	}
	groupID := m.selectedGroup.ID
	findBackMS := m.findBackMS
	findFrontMF := m.findFrontMF

	return func() tea.Msg {
		projects, err := client.ListGroupProjects(groupID)
		if err != nil {
			return searchDoneMsg{err: err}
		}

		var candidates []badRepoName
		backMSRe := regexp.MustCompile(`(?i)^BackMS`)
		frontMFRe := regexp.MustCompile(`(?i)^FrontMF`)

		for _, p := range projects {
			matched := false
			newName := ""

			if findBackMS && backMSRe.MatchString(p.Name) {
				newName = cleanupName(p.Name)
				matched = true
			} else if findFrontMF && frontMFRe.MatchString(p.Name) {
				newName = cleanupName(p.Name)
				matched = true
			}

			if matched && newName != p.Name {
				candidates = append(candidates, badRepoName{
					Project:     p,
					CurrentName: p.Name,
					NewName:     newName,
					CurrentPath: p.Path,
					NewPath:     strings.ToLower(newName),
				})
			}
		}

		return searchDoneMsg{candidates: candidates}
	}
}

func (m Model) cmdRename() tea.Cmd {
	client := m.cfg.OriginClient
	if m.serverChoice == 1 {
		client = m.cfg.DestClient
	}

	var toRename []badRepoName
	for _, c := range m.candidates {
		if c.Selected {
			toRename = append(toRename, c)
		}
	}

	return func() tea.Msg {
		var errors []string
		renamed := 0

		for _, item := range toRename {
			if err := client.RenameProject(item.Project.ID, item.NewName, item.NewPath); err != nil {
				errors = append(errors, fmt.Sprintf("%s: %v", item.CurrentName, err))
			} else {
				renamed++
			}
		}

		return renameDoneMsg{renamed: renamed, errors: errors}
	}
}
