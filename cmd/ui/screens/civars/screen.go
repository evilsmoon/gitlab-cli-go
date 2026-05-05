// Package civars implementa la gestión de variables CI/CD de un repositorio GitLab.
//
// Puede iniciarse de dos formas:
//   1. Flujo autónomo (desde menú principal): selección de servidor → grupo → repo → vars
//   2. Inyectado (desde repos screen): recibe repo directamente, va a vars
//
// Al terminar envía DoneMsg (volver al menú) o BackToReposMsg (volver a repos).
package civars

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	st "gl-migrate/cmd/ui/atoms/styles"
	"gl-migrate/cmd/ui/molecules/autocomplete"
	"gl-migrate/cmd/ui/molecules/forms"
	"gl-migrate/cmd/ui/molecules/repolist"
	"gl-migrate/internal/api"
	"gl-migrate/internal/store"
)

// DoneMsg indica al padre que debe volver al menú principal.
type DoneMsg struct{}

// BackToReposMsg indica al padre que debe volver a la pantalla de repos.
type BackToReposMsg struct{}

// BackTarget indica a dónde volver al salir.
type BackTarget int

const (
	BackToMenu  BackTarget = iota
	BackToRepos BackTarget = iota
)

type localStep int

const (
	stepSelectServer localStep = iota
	stepLoadGroups
	stepSelectGroup
	stepLoadRepoList
	stepSelectRepo
	stepLoadCIVars
	stepCIVarList
	stepCIVarForm
	stepCIVarConfirmDel
	stepCIVarView
	stepLoadSyncPreview
	stepCIVarSyncPreview
	stepSyncingVars
	stepSyncDone
)

// Config contiene las dependencias inyectadas por el padre.
type Config struct {
	OriginClient  *api.Client
	DestClient    *api.Client
	DB            *store.Store
	OriginURL     string
	DestURL       string
	PreloadedRepo *api.Project // si no es nil, omite la selección de servidor/grupo/repo
	ServerChoice  int
	ServerURL     string
	BackTo        BackTarget
}

// mensajes internos
type groupsLoadedMsg struct {
	groups []api.Group
	err    error
}
type repoListLoadedMsg struct {
	projects []api.Project
	err      error
}
type ciVarsLoadedMsg struct {
	vars []store.CIVariable
	err  error
}
type ciVarSavedMsg struct{ err error }
type ciVarDeletedMsg struct{ err error }
type syncPreviewMsg struct {
	creates []store.CIVariable
	updates []store.CIVariable
	deletes []api.CIVariable
	err     error
}
type syncDoneMsg struct {
	created, updated, deleted int
	errors                    []string
}

// Model es el estado completo de la pantalla de variables CI/CD.
type Model struct {
	step localStep
	cfg  Config

	serverChoice   int
	serverURL      string
	originAC       autocomplete.Model
	selectedOrigin *api.Group
	rl             repolist.Model
	selectedRepo   *api.Project

	ciVars       []store.CIVariable
	ciVarCursor  int
	ciVarRevealed bool
	varForm      forms.CIVarForm

	syncCreates []store.CIVariable
	syncUpdates []store.CIVariable
	syncDeletes []api.CIVariable
	syncErrors  []string
	syncCounts  [3]int

	spinner spinner.Model
	width   int
	height  int
}

// New crea la pantalla de variables CI/CD.
func New(cfg Config) Model {
	s := spinner.New()
	s.Spinner = spinner.Dot
	m := Model{
		cfg:          cfg,
		serverChoice: cfg.ServerChoice,
		serverURL:    cfg.ServerURL,
		originAC:     autocomplete.New(),
		spinner:      s,
	}
	if cfg.PreloadedRepo != nil {
		m.selectedRepo = cfg.PreloadedRepo
		m.step = stepLoadCIVars
	} else {
		m.step = stepSelectServer
	}
	return m
}

func (m Model) Init() tea.Cmd {
	if m.cfg.PreloadedRepo != nil {
		return tea.Batch(m.spinner.Tick, m.cmdLoadCIVars())
	}
	return nil
}

func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	// Propagar TODOS los mensajes al input activo — arregla cursor blink y typing
	var inputCmd tea.Cmd
	switch m.step {
	case stepSelectGroup:
		inputCmd = m.originAC.UpdateInput(msg)
	case stepSelectRepo:
		inputCmd = m.rl.UpdateInput(msg)
	case stepCIVarForm:
		m.varForm, inputCmd = m.varForm.Update(msg)
	}

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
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

	case repoListLoadedMsg:
		if msg.err != nil {
			return m, nil
		}
		m.rl = repolist.New()
		m.rl.SetProjects(msg.projects)
		m.step = stepSelectRepo
		return m, textinput.Blink

	case ciVarsLoadedMsg:
		if msg.err != nil {
			return m, nil
		}
		m.ciVars = msg.vars
		m.ciVarCursor = 0
		m.step = stepCIVarList
		return m, nil

	case ciVarSavedMsg:
		if msg.err != nil {
			return m, nil
		}
		m.step = stepLoadCIVars
		return m, tea.Batch(m.spinner.Tick, m.cmdLoadCIVars())

	case ciVarDeletedMsg:
		if msg.err != nil {
			return m, nil
		}
		m.step = stepLoadCIVars
		return m, tea.Batch(m.spinner.Tick, m.cmdLoadCIVars())

	case syncPreviewMsg:
		if msg.err != nil {
			return m, nil
		}
		m.syncCreates = msg.creates
		m.syncUpdates = msg.updates
		m.syncDeletes = msg.deletes
		m.step = stepCIVarSyncPreview
		return m, nil

	case syncDoneMsg:
		m.syncCounts = [3]int{msg.created, msg.updated, msg.deleted}
		m.syncErrors = msg.errors
		m.step = stepSyncDone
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
			return m, m.emitBack()
		case "enter":
			m.serverURL = m.cfg.OriginURL
			if m.serverChoice == 1 {
				m.serverURL = m.cfg.DestURL
			}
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
			m.selectedOrigin = g
			m.step = stepLoadRepoList
			return m, tea.Batch(m.spinner.Tick, m.cmdLoadRepoList())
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
			m.selectedRepo = p
			m.step = stepLoadCIVars
			return m, tea.Batch(m.spinner.Tick, m.cmdLoadCIVars())
		}

	case stepCIVarList:
		switch k {
		case "up", "k":
			if m.ciVarCursor > 0 {
				m.ciVarCursor--
			}
		case "down", "j":
			if m.ciVarCursor < len(m.ciVars)-1 {
				m.ciVarCursor++
			}
		case "n":
			m.varForm = forms.NewCIVarForm()
			m.step = stepCIVarForm
			return m, textinput.Blink
		case "e":
			if len(m.ciVars) > 0 {
				v := m.ciVars[m.ciVarCursor]
				f := forms.NewCIVarForm()
				f.Key.SetValue(v.Key)
				f.Value.SetValue(v.Value)
				f.EnvScope.SetValue(v.EnvironmentScope)
				f.Description.SetValue(v.Description)
				f.Protected = v.Protected
				f.ExpandRef = v.Raw
				if v.Hidden {
					f.Visibility = 2
				} else if v.Masked {
					f.Visibility = 1
				}
				f.EditingID = v.ID
				m.varForm = f
				m.step = stepCIVarForm
				return m, textinput.Blink
			}
		case "d":
			if len(m.ciVars) > 0 {
				v := m.ciVars[m.ciVarCursor]
				f := forms.NewCIVarForm()
				f.Key.SetValue(v.Key + "_copy")
				f.Value.SetValue(v.Value)
				f.EnvScope.SetValue(v.EnvironmentScope)
				f.Description.SetValue(v.Description)
				f.Protected = v.Protected
				f.ExpandRef = v.Raw
				if v.Hidden {
					f.Visibility = 2
				} else if v.Masked {
					f.Visibility = 1
				}
				f.EditingID = 0
				m.varForm = f
				m.step = stepCIVarForm
				return m, textinput.Blink
			}
		case "v":
			if len(m.ciVars) > 0 {
				m.ciVarRevealed = false
				m.step = stepCIVarView
			}
		case "c":
			if len(m.ciVars) > 0 {
				v := m.ciVars[m.ciVarCursor]
				if !v.Hidden {
					copyToClipboard(v.Value)
				}
			}
		case "s":
			m.step = stepLoadSyncPreview
			return m, tea.Batch(m.spinner.Tick, m.cmdLoadSyncPreview())
		case "r":
			if m.cfg.DB != nil && m.selectedRepo != nil {
				for _, v := range m.ciVars {
					_ = m.cfg.DB.Delete(v.ID)
				}
			}
			m.ciVars = nil
			m.step = stepLoadCIVars
			return m, tea.Batch(m.spinner.Tick, m.cmdLoadCIVars())
		case "esc":
			return m, m.emitBack()
		}

	case stepCIVarForm:
		switch k {
		case "tab":
			m.varForm.FocusField((m.varForm.Focus + 1) % forms.CIFormFields)
			return m, textinput.Blink
		case "shift+tab":
			m.varForm.FocusField((m.varForm.Focus - 1 + forms.CIFormFields) % forms.CIFormFields)
			return m, textinput.Blink
		case " ":
			switch m.varForm.Focus {
			case 3:
				m.varForm.Visibility = (m.varForm.Visibility + 1) % 3
			case 4:
				m.varForm.Protected = !m.varForm.Protected
			case 5:
				m.varForm.ExpandRef = !m.varForm.ExpandRef
			}
		case "esc":
			m.step = stepCIVarList
		case "enter":
			key := strings.TrimSpace(m.varForm.Key.Value())
			value := strings.TrimSpace(m.varForm.Value.Value())
			if key == "" || value == "" {
				return m, nil
			}
			scope := strings.TrimSpace(m.varForm.EnvScope.Value())
			if scope == "" {
				scope = "*"
			}
			v := store.CIVariable{
				ID:               m.varForm.EditingID,
				ServerURL:        m.serverURL,
				ProjectID:        m.selectedRepo.ID,
				ProjectPath:      m.selectedRepo.PathWithNamespace,
				Key:              key,
				Value:            value,
				VariableType:     "env_var",
				Protected:        m.varForm.Protected,
				Masked:           m.varForm.Visibility >= 1,
				Hidden:           m.varForm.Visibility == 2,
				Raw:              m.varForm.ExpandRef,
				EnvironmentScope: scope,
				Description:      strings.TrimSpace(m.varForm.Description.Value()),
			}
			return m, m.cmdSaveVar(v)
		}

	case stepCIVarConfirmDel:
		switch strings.ToLower(k) {
		case "s", "y", "enter":
			if len(m.ciVars) > 0 {
				return m, m.cmdDeleteVar(m.ciVars[m.ciVarCursor].ID)
			}
		case "n", "esc":
			m.step = stepCIVarList
		}

	case stepCIVarView:
		switch strings.ToLower(k) {
		case "v":
			m.ciVarRevealed = !m.ciVarRevealed
		case "c":
			if len(m.ciVars) > 0 {
				copyToClipboard(m.ciVars[m.ciVarCursor].Value)
			}
		case "esc", "q":
			m.step = stepCIVarList
		}

	case stepCIVarSyncPreview:
		switch strings.ToLower(k) {
		case "enter", "s", "y":
			if len(m.syncCreates)+len(m.syncUpdates)+len(m.syncDeletes) == 0 {
				m.step = stepCIVarList
				return m, nil
			}
			m.step = stepSyncingVars
			return m, tea.Batch(m.spinner.Tick, m.cmdApplySync())
		case "esc", "n":
			m.step = stepCIVarList
		}

	case stepSyncDone:
		if k == "enter" || k == "esc" {
			m.step = stepLoadCIVars
			return m, tea.Batch(m.spinner.Tick, m.cmdLoadCIVars())
		}
	}

	return m, nil
}

func (m Model) emitBack() tea.Cmd {
	if m.cfg.BackTo == BackToRepos {
		return emit(BackToReposMsg{})
	}
	return emit(DoneMsg{})
}

// View renderiza la pantalla actual de variables CI/CD.
func (m Model) View(sep string) string {
	var b strings.Builder

	switch m.step {
	case stepSelectServer:
		b.WriteString(st.Subtitle.Render("  Selecciona el servidor") + "\n\n")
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
		label := m.cfg.OriginURL
		if m.serverChoice == 1 {
			label = m.cfg.DestURL
		}
		b.WriteString(m.originAC.View("Grupo — " + label))

	case stepLoadRepoList:
		b.WriteString(fmt.Sprintf("  %s  Cargando proyectos...\n", m.spinner.View()))

	case stepSelectRepo:
		groupName := ""
		if m.selectedOrigin != nil {
			groupName = m.selectedOrigin.FullPath + " — "
		}
		b.WriteString(m.rl.View(groupName, m.height))

	case stepLoadCIVars:
		b.WriteString(fmt.Sprintf("  %s  Cargando variables...\n", m.spinner.View()))

	case stepCIVarList:
		if m.selectedRepo != nil {
			b.WriteString(st.Subtitle.Render(fmt.Sprintf(
				"  ⊞ Variables CI/CD — %s", m.selectedRepo.Path)) + "\n")
			b.WriteString(st.Dim.Render(fmt.Sprintf(
				"  %s   •   %d variable(s)",
				m.serverURL, len(m.ciVars))) + "\n\n")
		}
		if len(m.ciVars) == 0 {
			b.WriteString(st.Dim.Render("  Sin variables. Presiona n para agregar.") + "\n")
		} else {
			b.WriteString(st.Dim.Render(fmt.Sprintf(
				"  %-28s %-14s %-12s %s", "KEY", "AMBIENTE", "VISIBILIDAD", "PROTEGIDA")) + "\n")
			b.WriteString(st.Dim.Render(strings.Repeat("─", max(m.width, 72))) + "\n")
			maxV := max(m.height-14, 3)
			start := 0
			if m.ciVarCursor >= maxV {
				start = m.ciVarCursor - maxV + 1
			}
			end := min(start+maxV, len(m.ciVars))
			for i, v := range m.ciVars[start:end] {
				idx := start + i
				cur := "  "
				if idx == m.ciVarCursor {
					cur = st.Selected.Render("▶ ")
				}
				vis := st.Check.Render("Visible")
				if v.Hidden {
					vis = st.Err.Render("M+Hidden")
				} else if v.Masked {
					vis = st.Warn.Render("Masked")
				}
				prot := st.Dim.Render("No")
				if v.Protected {
					prot = st.Check.Render("Sí")
				}
				scope := v.EnvironmentScope
				if scope == "" {
					scope = "*"
				}
				b.WriteString(fmt.Sprintf("%s%-28s %-14s %-12s %s\n",
					cur, st.Menu.Render(v.Key), scope, vis, prot))
			}
		}
		b.WriteString("\n" + st.Dim.Render(
			"  n nueva    e editar    d duplicar    v ver/ocultar    c copiar    s sync→GitLab    r recargar API    Esc volver"))

	case stepCIVarForm:
		f := m.varForm
		title := "Nueva variable CI/CD"
		if f.EditingID > 0 {
			title = "Editar variable CI/CD"
		}
		if m.selectedRepo != nil {
			title += " — " + m.selectedRepo.Path
		}
		b.WriteString(st.Subtitle.Render("  ⊞ "+title) + "\n")
		b.WriteString(sep + "\n\n")

		fieldInput := func(idx int, label string, inp textinput.Model) {
			cur := "  "
			if f.Focus == idx {
				cur = st.Selected.Render("▶ ")
			}
			b.WriteString(cur + st.InfoKey.Render(fmt.Sprintf("%-24s", label)) + inp.View() + "\n")
		}
		field := func(idx int, label, value string) {
			cur := "  "
			if f.Focus == idx {
				cur = st.Selected.Render("▶ ")
			}
			b.WriteString(cur + st.InfoKey.Render(fmt.Sprintf("%-24s", label)) + value + "\n")
		}

		fieldInput(0, "Key:", f.Key)
		fieldInput(1, "Value:", f.Value)
		fieldInput(2, "Environment scope:", f.EnvScope)

		visLabels := []string{"Visible", "Masked", "Masked + Hidden"}
		visIcons := []string{st.Check.Render("● Visible"), st.Warn.Render("● Masked"), st.Err.Render("● Masked + Hidden")}
		field(3, "Visibility:", visIcons[f.Visibility])
		b.WriteString(st.Dim.Render(fmt.Sprintf("                            %s | %s | %s",
			visLabels[0], visLabels[1], visLabels[2])) + "\n")

		protIcon := st.Dim.Render("☐ No")
		if f.Protected {
			protIcon = st.Check.Render("☑ Sí — solo ramas/tags protegidos")
		}
		field(4, "Protect variable:", protIcon)

		expandIcon := st.Dim.Render("☐ No")
		if f.ExpandRef {
			expandIcon = st.Check.Render("☑ Sí — tratar $ como referencia")
		}
		field(5, "Expand variable ref:", expandIcon)
		fieldInput(6, "Description:", f.Description)
		b.WriteString("\n" + st.Dim.Render("  Tab/↑↓ navegar    Espacio toggle (campos 3-5)    Enter guardar    Esc cancelar"))

	case stepCIVarConfirmDel:
		if len(m.ciVars) > 0 {
			v := m.ciVars[m.ciVarCursor]
			b.WriteString(st.Err.Render("  ¿Eliminar variable?") + "\n\n")
			b.WriteString(fmt.Sprintf("  %s  =  %s\n",
				st.Menu.Render(v.Key), st.Dim.Render(strings.Repeat("•", min(len(v.Value), 20)))))
			b.WriteString(fmt.Sprintf("  Ambiente: %s\n\n", v.EnvironmentScope))
			b.WriteString("  " + st.Check.Render("[s]") + " confirmar    " + st.Dim.Render("[n]") + " cancelar")
		}

	case stepLoadSyncPreview:
		b.WriteString(fmt.Sprintf("  %s  Comparando con GitLab...\n", m.spinner.View()))

	case stepCIVarSyncPreview:
		proj := ""
		if m.selectedRepo != nil {
			proj = " — " + m.selectedRepo.Path
		}
		b.WriteString(st.Subtitle.Render("  ⟳ Sincronizar variables CI/CD"+proj) + "\n")
		b.WriteString(st.Dim.Render("  Cambios pendientes que se aplicarán en GitLab:") + "\n")
		b.WriteString(sep + "\n\n")
		total := len(m.syncCreates) + len(m.syncUpdates) + len(m.syncDeletes)
		if total == 0 {
			b.WriteString(st.Check.Render("  ✓ Sin cambios — la base local está sincronizada con GitLab") + "\n\n")
			b.WriteString(st.Dim.Render("  Esc volver"))
			break
		}
		if len(m.syncCreates) > 0 {
			b.WriteString(st.Check.Render(fmt.Sprintf("  ✚ NUEVAS (%d):", len(m.syncCreates))) + "\n")
			for _, v := range m.syncCreates {
				b.WriteString(fmt.Sprintf("    %-30s  [%s]\n", st.Menu.Render(v.Key), v.EnvironmentScope))
			}
			b.WriteString("\n")
		}
		if len(m.syncUpdates) > 0 {
			b.WriteString(st.Warn.Render(fmt.Sprintf("  ✎ MODIFICADAS (%d):", len(m.syncUpdates))) + "\n")
			for _, v := range m.syncUpdates {
				b.WriteString(fmt.Sprintf("    %-30s  [%s]\n", st.Menu.Render(v.Key), v.EnvironmentScope))
			}
			b.WriteString("\n")
		}
		if len(m.syncDeletes) > 0 {
			b.WriteString(st.Err.Render(fmt.Sprintf("  ✖ ELIMINAR en GitLab (%d):", len(m.syncDeletes))) + "\n")
			for _, v := range m.syncDeletes {
				b.WriteString(fmt.Sprintf("    %-30s  [%s]\n", st.Menu.Render(v.Key), v.EnvironmentScope))
			}
			b.WriteString("\n")
		}
		b.WriteString(sep + "\n")
		b.WriteString(st.Warn.Render(fmt.Sprintf("  %d cambio(s) serán aplicados en GitLab", total)) + "\n\n")
		b.WriteString("  " + st.Check.Render("[Enter/s]") + " aplicar ahora    " + st.Dim.Render("[n/Esc]") + " cancelar")

	case stepCIVarView:
		if m.selectedRepo != nil && len(m.ciVars) > 0 {
			v := m.ciVars[m.ciVarCursor]
			b.WriteString(st.Subtitle.Render("  ⊞ Detalle de Variable — "+m.selectedRepo.Path) + "\n")
			b.WriteString(sep + "\n\n")
			row := func(k, val string) {
				b.WriteString(fmt.Sprintf("  %s  %s\n", st.InfoKey.Render(fmt.Sprintf("%-24s", k)), val))
			}
			row("Key:", st.Menu.Render(v.Key))
			valueDisplay := v.Value
			if !m.ciVarRevealed && (v.Hidden || v.Masked) {
				valueDisplay = strings.Repeat("•", min(len(v.Value), 30))
			}
			row("Value:", valueDisplay)
			scope := v.EnvironmentScope
			if scope == "" {
				scope = "*"
			}
			row("Environment:", scope)
			vis := st.Check.Render("Visible")
			if v.Hidden {
				vis = st.Err.Render("M+Hidden")
			} else if v.Masked {
				vis = st.Warn.Render("Masked")
			}
			row("Visibility:", vis)
			prot := st.Dim.Render("No")
			if v.Protected {
				prot = st.Check.Render("Sí")
			}
			row("Protected:", prot)
			exp := st.Dim.Render("No")
			if v.Raw {
				exp = st.Check.Render("Sí")
			}
			row("Expand ref:", exp)
			if v.Description != "" {
				row("Description:", v.Description)
			}
			b.WriteString("\n" + st.Dim.Render("  v revelar/ocultar    c copiar    Esc volver"))
		}

	case stepSyncingVars:
		b.WriteString(fmt.Sprintf("  %s  Sincronizando con GitLab...\n", m.spinner.View()))

	case stepSyncDone:
		b.WriteString(st.Subtitle.Render("  ⟳ Resultado de sincronización") + "\n\n")
		if m.selectedRepo != nil {
			b.WriteString(st.Dim.Render("  "+m.selectedRepo.PathWithNamespace) + "\n\n")
		}
		b.WriteString(st.Check.Render(fmt.Sprintf("  ✚ Creadas:      %d", m.syncCounts[0])) + "\n")
		b.WriteString(st.Warn.Render(fmt.Sprintf("  ✎ Actualizadas: %d", m.syncCounts[1])) + "\n")
		b.WriteString(st.Err.Render(fmt.Sprintf("  ✖ Eliminadas:   %d", m.syncCounts[2])) + "\n")
		if len(m.syncErrors) > 0 {
			b.WriteString("\n" + st.Err.Render("  Errores:") + "\n")
			for _, e := range m.syncErrors {
				b.WriteString("    " + st.Err.Render("• "+e) + "\n")
			}
		} else {
			b.WriteString("\n" + st.Check.Render("  ✅ Sincronización completada sin errores") + "\n")
		}
		b.WriteString("\n" + st.Dim.Render("  Enter / Esc para volver a las variables"))
	}

	return b.String()
}


func emit(msg tea.Msg) tea.Cmd { return func() tea.Msg { return msg } }

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
