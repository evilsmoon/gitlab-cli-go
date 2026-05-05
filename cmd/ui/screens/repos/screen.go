// Package repos implementa el flujo de configuración y gestión de repositorios.
//
// Flujo interno:
//   stepSelectServer → stepLoadGroups → stepSelectGroup → stepLoadRepoList →
//   stepSelectRepo → stepRepoMenu → [stepRepoInfo | stepLoadEnvs → stepRepoEnvs |
//   stepRepoConfirmDelete → stepDeletingRepo → stepDone]
//
// Las variables CI/CD se delegan al screen civars vía ShowCIVarsMsg.
package repos

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	zone "github.com/lrstanley/bubblezone"

	st "gl-migrate/cmd/ui/atoms/styles"
	"gl-migrate/cmd/ui/molecules/autocomplete"
	"gl-migrate/cmd/ui/molecules/forms"
	"gl-migrate/cmd/ui/molecules/repolist"
	"gl-migrate/internal/api"
	"gl-migrate/internal/mailer"
	"gl-migrate/internal/store"
)

// DoneMsg indica al padre que debe volver al menú.
type DoneMsg struct{}

// ShowCIVarsMsg pide al padre que abra la pantalla de variables CI/CD para este repo.
type ShowCIVarsMsg struct {
	Repo         *api.Project
	ServerChoice int
	ServerURL    string
	OriginClient *api.Client
	DestClient   *api.Client
}

type localStep int

const (
	stepSelectServer localStep = iota
	stepLoadGroups
	stepSelectGroup
	stepLoadRepoList
	stepSelectRepo
	stepRepoMenu
	stepRepoInfo
	stepLoadEnvs
	stepRepoEnvs
	stepEnvEdit
	stepConfirmDeleteEnv
	stepDeletingEnv
	stepSavingEnv
	stepRepoConfirmDelete
	stepConfirmBackup
	stepBackingUp
	stepDeletingRepo
	stepGuideEmailEdit        // textarea — editar cuerpo del correo
	stepGuideEmailRecipients  // gestionar To / CC / Asunto
	stepSendingEmail          // spinner enviando
	stepEmailSent             // resultado
	stepDone
)

// Config contiene las dependencias inyectadas por el padre.
type Config struct {
	Action       int
	OriginClient *api.Client
	DestClient   *api.Client
	OriginURL    string
	DestURL      string
	DB           *store.Store
	SMTP         mailer.Config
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
type envsLoadedMsg struct {
	envs []api.Environment
	err  error
}
type envSavedMsg struct{ err error }
type envDeletedMsg struct{ err error }
type repoDeletedMsg struct{ err error }
type repoBackedUpMsg struct {
	path string
	err  error
}
type guideEmailCopiedMsg struct{}
type emailSentMsg struct{ err error }
type envSyncDoneMsg struct {
	envs   []api.Environment
	result store.SyncResult
	err    error
}

// Model es el estado de la pantalla de gestión de repositorios.
type Model struct {
	step localStep
	cfg  Config

	serverChoice   int
	originAC       autocomplete.Model
	selectedOrigin *api.Group

	rl             repolist.Model
	selectedRepo   *api.Project
	repoMenuCursor int

	environments []api.Environment
	envCursor    int
	envForm      forms.EnvForm

	backupPath string

	// flujo de correo
	emailEditor    textarea.Model
	emailSubject   string
	emailTo        []string
	emailCC        []string
	recipientInput textinput.Model
	recipientMode  string // "to" o "cc"
	recipientCursor int
	emailSendErr   error
	emailSent      bool

	spinner spinner.Model
	width   int
	height  int
}

// New crea la pantalla de gestión de repositorios.
func New(cfg Config) Model {
	s := spinner.New()
	s.Spinner = spinner.Dot
	return Model{
		step:     stepSelectServer,
		cfg:      cfg,
		originAC: autocomplete.New(),
		spinner:  s,
	}
}

func (m Model) Init() tea.Cmd { return nil }

func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	// Propagar TODOS los mensajes al input activo — arregla cursor blink y typing
	var inputCmd tea.Cmd
	switch m.step {
	case stepSelectGroup:
		inputCmd = m.originAC.UpdateInput(msg)
	case stepSelectRepo:
		inputCmd = m.rl.UpdateInput(msg)
	case stepEnvEdit:
		m.envForm, inputCmd = m.envForm.Update(msg)
	case stepGuideEmailEdit:
		m.emailEditor, inputCmd = m.emailEditor.Update(msg)
	case stepGuideEmailRecipients:
		if m.recipientMode != "" {
			m.recipientInput, inputCmd = m.recipientInput.Update(msg)
		}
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

	case envsLoadedMsg:
		if msg.err != nil {
			return m, nil
		}
		m.environments = msg.envs
		m.step = stepRepoEnvs
		return m, nil

	case envSavedMsg:
		if msg.err != nil {
			return m, nil
		}
		m.step = stepLoadEnvs
		return m, tea.Batch(m.spinner.Tick, m.cmdLoadEnvs())

	case envDeletedMsg:
		if msg.err != nil {
			return m, nil
		}
		m.step = stepLoadEnvs
		return m, tea.Batch(m.spinner.Tick, m.cmdLoadEnvs())

	case guideEmailCopiedMsg:
		return m, nil

	case emailSentMsg:
		m.emailSendErr = msg.err
		m.emailSent = msg.err == nil
		m.step = stepEmailSent
		return m, nil

	case repoBackedUpMsg:
		if msg.err != nil {
			return m, nil
		}
		m.backupPath = msg.path
		m.step = stepDeletingRepo
		return m, tea.Batch(m.spinner.Tick, m.cmdDeleteRepo())

	case repoDeletedMsg:
		if msg.err != nil {
			return m, nil
		}
		m.step = stepDone
		return m, nil

	case envSyncDoneMsg:
		if msg.err != nil {
			return m, nil
		}
		m.environments = msg.envs
		m.step = stepRepoEnvs
		return m, nil

	case tea.MouseMsg:
		return m.handleMouse(msg)

	case tea.KeyMsg:
		m2, keyCmd := m.handleKey(msg)
		return m2, tea.Batch(inputCmd, keyCmd)
	}

	return m, inputCmd
}

func (m Model) handleMouse(msg tea.MouseMsg) (Model, tea.Cmd) {
	if msg.Button != tea.MouseButtonLeft || msg.Action != tea.MouseActionPress {
		return m, nil
	}
	switch m.step {
	case stepSelectServer:
		for i := 0; i < 2; i++ {
			if zone.Get(fmt.Sprintf("repos-srv-%d", i)).InBounds(msg) {
				m.serverChoice = i
				return m, nil
			}
		}
	case stepSelectGroup:
		if idx := m.originAC.HandleMouse(msg); idx >= 0 {
			return m, nil
		}
	case stepSelectRepo:
		m.rl.HandleMouse(msg)
	case stepRepoMenu:
		for i := 0; i < 4; i++ {
			if zone.Get(fmt.Sprintf("repos-menu-%d", i)).InBounds(msg) {
				m.repoMenuCursor = i
				return m.execRepoMenu()
			}
		}
	}
	return m, nil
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
			return m, nil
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
			m.repoMenuCursor = 0
			m.step = stepRepoMenu
		}

	case stepRepoMenu:
		switch k {
		case "up", "k":
			if m.repoMenuCursor > 0 {
				m.repoMenuCursor--
			}
		case "down", "j":
			if m.repoMenuCursor < 4 {
				m.repoMenuCursor++
			}
		case "1":
			m.repoMenuCursor = 0
			return m.execRepoMenu()
		case "2":
			m.repoMenuCursor = 1
			return m.execRepoMenu()
		case "3":
			m.repoMenuCursor = 2
			return m.execRepoMenu()
		case "4":
			m.repoMenuCursor = 3
			return m.execRepoMenu()
		case "5":
			m.repoMenuCursor = 4
			return m.execRepoMenu()
		case "esc":
			m.step = stepSelectRepo
		case "enter":
			return m.execRepoMenu()
		}

	case stepGuideEmailEdit:
		switch k {
		case "ctrl+s":
			m.step = stepGuideEmailRecipients
		case "esc":
			m.emailEditor.Blur()
			m.step = stepRepoMenu
		}
		// resto de teclas las consume el textarea (procesado en UpdateInput arriba)

	case stepGuideEmailRecipients:
		if m.recipientMode != "" {
			switch k {
			case "enter":
				v := strings.TrimSpace(m.recipientInput.Value())
				if v != "" {
					if m.recipientMode == "to" {
						m.emailTo = append(m.emailTo, v)
					} else {
						m.emailCC = append(m.emailCC, v)
					}
				}
				m.recipientMode = ""
				m.recipientInput.SetValue("")
				m.recipientInput.Blur()
			case "esc":
				m.recipientMode = ""
				m.recipientInput.SetValue("")
				m.recipientInput.Blur()
			}
			return m, nil
		}
		switch k {
		case "t", "T":
			m.recipientMode = "to"
			m.recipientInput = textinput.New()
			m.recipientInput.Placeholder = "correo@empresa.com"
			m.recipientInput.CharLimit = 256
			m.recipientInput.Focus()
			return m, textinput.Blink
		case "c", "C":
			m.recipientMode = "cc"
			m.recipientInput = textinput.New()
			m.recipientInput.Placeholder = "correo@empresa.com"
			m.recipientInput.CharLimit = 256
			m.recipientInput.Focus()
			return m, textinput.Blink
		case "d", "D":
			allRcpt := append(append([]string{}, m.emailTo...), m.emailCC...)
			if m.recipientCursor < len(allRcpt) {
				if m.recipientCursor < len(m.emailTo) {
					m.emailTo = append(m.emailTo[:m.recipientCursor], m.emailTo[m.recipientCursor+1:]...)
				} else {
					i := m.recipientCursor - len(m.emailTo)
					m.emailCC = append(m.emailCC[:i], m.emailCC[i+1:]...)
				}
				total := len(m.emailTo) + len(m.emailCC)
				if m.recipientCursor >= total && m.recipientCursor > 0 {
					m.recipientCursor--
				}
			}
		case "up", "k":
			if m.recipientCursor > 0 {
				m.recipientCursor--
			}
		case "down", "j":
			total := len(m.emailTo) + len(m.emailCC)
			if m.recipientCursor < total-1 {
				m.recipientCursor++
			}
		case "enter":
			if !m.cfg.SMTP.Enabled() {
				return m, nil
			}
			m.step = stepSendingEmail
			return m, tea.Batch(m.spinner.Tick, m.cmdSendEmail())
		case "esc":
			m.step = stepGuideEmailEdit
			m.emailEditor.Focus()
		}

	case stepEmailSent:
		if k == "enter" || k == "esc" || k == "q" {
			m.step = stepRepoMenu
		}

	case stepRepoInfo:
		switch k {
		case "d":
			if m.selectedRepo != nil {
				m.step = stepLoadEnvs
				return m, tea.Batch(m.spinner.Tick, m.cmdCreateDefaultEnvironments())
			}
		case "esc", "enter", "q":
			m.step = stepRepoMenu
		}

	case stepRepoEnvs:
		switch k {
		case "up", "k":
			if m.envCursor > 0 {
				m.envCursor--
			}
		case "down", "j":
			if m.envCursor < len(m.environments)-1 {
				m.envCursor++
			}
		case "s":
			return m, tea.Batch(m.spinner.Tick, m.cmdSyncEnvironments())
		case "n":
			m.envForm = forms.NewEnvForm()
			m.envForm.EnvID = 0
			m.step = stepEnvEdit
			return m, textinput.Blink
		case "?":
			if m.envCursor < len(m.environments) {
				env := m.environments[m.envCursor]
				f := forms.NewEnvForm()
				f.Name.SetValue(env.Name)
				f.ExternalURL.SetValue(env.ExternalURL)
				f.EnvID = env.ID
				m.envForm = f
				m.step = stepEnvEdit
				return m, textinput.Blink
			}
		case "d":
			if m.envCursor < len(m.environments) {
				m.step = stepConfirmDeleteEnv
			}
		case "esc", "q":
			m.step = stepRepoMenu
		}

	case stepEnvEdit:
		switch k {
		case "tab":
			m.envForm.FocusField((m.envForm.Focus + 1) % 2)
			return m, textinput.Blink
		case "shift+tab":
			m.envForm.FocusField((m.envForm.Focus - 1 + 2) % 2)
			return m, textinput.Blink
		case "esc":
			m.step = stepRepoEnvs
		case "enter":
			name := strings.TrimSpace(m.envForm.Name.Value())
			if name == "" {
				return m, nil
			}
			url := strings.TrimSpace(m.envForm.ExternalURL.Value())
			m.step = stepSavingEnv
			return m, tea.Batch(m.spinner.Tick, m.cmdSaveEnv(name, url))
		}

	case stepConfirmDeleteEnv:
		switch strings.ToLower(k) {
		case "s", "y", "enter":
			if m.envCursor < len(m.environments) {
				m.step = stepDeletingEnv
				return m, tea.Batch(m.spinner.Tick, m.cmdDeleteEnv(m.environments[m.envCursor].ID))
			}
		case "n", "esc":
			m.step = stepRepoEnvs
		}

	case stepRepoConfirmDelete:
		switch strings.ToLower(k) {
		case "s", "y", "enter":
			if m.selectedRepo == nil {
				return m, nil
			}
			m.step = stepConfirmBackup
		case "n", "esc":
			m.step = stepRepoMenu
		}

	case stepConfirmBackup:
		switch strings.ToLower(k) {
		case "s", "y":
			m.step = stepBackingUp
			return m, tea.Batch(m.spinner.Tick, m.cmdBackupRepo())
		case "n", "enter":
			m.step = stepDeletingRepo
			return m, tea.Batch(m.spinner.Tick, m.cmdDeleteRepo())
		case "esc":
			m.step = stepRepoMenu
		}

	case stepDone:
		if k == "enter" || k == "esc" || k == "q" {
			return m, emit(DoneMsg{})
		}
	}

	return m, nil
}

func (m Model) execRepoMenu() (Model, tea.Cmd) {
	switch m.repoMenuCursor {
	case 0: // Info
		m.step = stepRepoInfo
	case 1: // Ambientes
		m.step = stepLoadEnvs
		return m, tea.Batch(m.spinner.Tick, m.cmdLoadEnvs())
	case 2: // Variables CI/CD
		return m, emit(ShowCIVarsMsg{
			Repo:         m.selectedRepo,
			ServerChoice: m.serverChoice,
			ServerURL:    m.serverURL(),
			OriginClient: m.cfg.OriginClient,
			DestClient:   m.cfg.DestClient,
		})
	case 3: // Eliminar
		m.step = stepRepoConfirmDelete
	case 4: // Correo de migración
		ta := textarea.New()
		ta.SetWidth(max(m.width-8, 60))
		ta.SetHeight(max(m.height-10, 15))
		ta.CharLimit = 0 // sin límite de caracteres
		ta.SetValue(m.repoNewURLEmail())
		ta.Focus()
		m.emailEditor = ta
		m.emailSubject = "Repositorio disponible en nuevo servidor — " + m.selectedRepo.Path
		m.emailTo = append([]string{}, m.cfg.SMTP.Primary...)
		m.emailCC = nil
		m.recipientCursor = 0
		m.recipientMode = ""
		m.emailSent = false
		m.emailSendErr = nil
		m.step = stepGuideEmailEdit
	}
	return m, nil
}

func (m Model) serverURL() string {
	if m.serverChoice == 1 {
		return m.cfg.DestURL
	}
	return m.cfg.OriginURL
}

func (m Model) activeClient() *api.Client {
	if m.serverChoice == 1 {
		return m.cfg.DestClient
	}
	return m.cfg.OriginClient
}

// View renderiza la pantalla actual de gestión de repos.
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
			b.WriteString(zone.Mark(fmt.Sprintf("repos-srv-%d", i), cur+s) + "\n")
		}
		b.WriteString("\n" + st.Dim.Render("  ↑↓ navegar    Enter continuar    Esc menú"))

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

	case stepRepoMenu:
		if m.selectedRepo == nil {
			break
		}
		p := m.selectedRepo
		b.WriteString(st.Subtitle.Render("  ⚙  Configurar repositorio") + "\n")
		b.WriteString(fmt.Sprintf("  %s\n", st.Selected.Render(p.PathWithNamespace)))
		b.WriteString(sep + "\n\n")
		opts := []struct{ key, icon, label string }{
			{"1", "ℹ", "Ver información del repositorio"},
			{"2", "🌍", "Ambientes (Environments)"},
			{"3", "⊞", "Variables CI/CD (SQLite)"},
			{"4", "🗑", "Eliminar repositorio"},
			{"5", "✉", "Correo de migración para el equipo"},
		}
		for i, o := range opts {
			cur := "  "
			if i == m.repoMenuCursor {
				cur = st.Selected.Render("▶ ")
			}
			row := fmt.Sprintf("%s%s %s  %s", cur, st.Menu.Render(o.key), st.Accent.Render(o.icon), o.label)
			b.WriteString(zone.Mark(fmt.Sprintf("repos-menu-%d", i), row) + "\n")
		}
		b.WriteString("\n" + st.Dim.Render("  ↑↓ / 1-5 navegar    Enter seleccionar    Esc volver"))

	case stepGuideEmailEdit:
		if m.selectedRepo == nil {
			break
		}
		b.WriteString(st.Subtitle.Render("  ✉  Editar correo — "+m.selectedRepo.Path) + "\n")
		b.WriteString(st.Dim.Render("  Edita el mensaje antes de enviarlo al equipo.") + "\n")
		b.WriteString(sep + "\n\n")
		b.WriteString(m.emailEditor.View() + "\n")
		b.WriteString(sep + "\n")
		b.WriteString(st.Dim.Render("  Ctrl+S continuar → destinatarios    Esc volver"))

	case stepGuideEmailRecipients:
		if m.selectedRepo == nil {
			break
		}
		b.WriteString(st.Subtitle.Render("  ✉  Destinatarios — "+m.selectedRepo.Path) + "\n")
		b.WriteString(sep + "\n\n")

		// Asunto
		b.WriteString(st.Dim.Render("  Asunto: ") + m.emailSubject + "\n\n")

		// Lista To + CC unificada
		allTo := append(append([]string{}, m.emailTo...), m.emailCC...)
		b.WriteString(st.InfoKey.Render(fmt.Sprintf("  %-6s", "To:")) + "\n")
		for i, addr := range m.emailTo {
			cur := "    "
			if i == m.recipientCursor {
				cur = st.Selected.Render("  ▶ ")
			}
			b.WriteString(cur + addr + "\n")
		}
		if len(m.emailCC) > 0 {
			b.WriteString(st.InfoKey.Render(fmt.Sprintf("\n  %-6s", "CC:")) + "\n")
			for i, addr := range m.emailCC {
				idx := len(m.emailTo) + i
				cur := "    "
				if idx == m.recipientCursor {
					cur = st.Selected.Render("  ▶ ")
				}
				b.WriteString(cur + addr + "\n")
			}
		}
		_ = allTo

		if m.recipientMode != "" {
			label := "Agregar To:"
			if m.recipientMode == "cc" {
				label = "Agregar CC:"
			}
			b.WriteString("\n  " + st.Dim.Render(label) + " " + m.recipientInput.View() + "\n")
		}

		b.WriteString("\n" + sep + "\n")
		if !m.cfg.SMTP.Enabled() {
			b.WriteString(st.Warn.Render("  ⚠ SMTP no configurado — ve a Configuración primero") + "\n")
		}
		b.WriteString(st.Dim.Render("  t agregar To    c agregar CC    d eliminar    ↑↓ navegar"))
		b.WriteString("\n" + st.Dim.Render("  Enter enviar    Esc ← editar"))

	case stepSendingEmail:
		b.WriteString(fmt.Sprintf("  %s  Enviando correo...\n", m.spinner.View()))

	case stepEmailSent:
		if m.emailSendErr != nil {
			b.WriteString(st.Err.Render("  ✗ Error al enviar el correo") + "\n\n")
			b.WriteString(fmt.Sprintf("  %s\n\n", st.Dim.Render(m.emailSendErr.Error())))
		} else {
			b.WriteString(st.Check.Render("  ✓ Correo enviado correctamente") + "\n\n")
			b.WriteString(fmt.Sprintf("  Para: %s\n", strings.Join(m.emailTo, ", ")))
			if len(m.emailCC) > 0 {
				b.WriteString(fmt.Sprintf("  CC:   %s\n", strings.Join(m.emailCC, ", ")))
			}
		}
		b.WriteString("\n" + st.Dim.Render("  Enter / Esc volver al menú"))

	case stepRepoInfo:
		if m.selectedRepo == nil {
			break
		}
		p := m.selectedRepo
		b.WriteString(st.Subtitle.Render("  ℹ  Información del repositorio") + "\n\n")
		row := func(k, v string) {
			b.WriteString(fmt.Sprintf("  %s  %s\n", st.InfoKey.Render(fmt.Sprintf("%-22s", k)), v))
		}
		row("Nombre:", p.Name)
		row("Path:", p.PathWithNamespace)
		row("Rama por defecto:", p.DefaultBranch)
		row("Visibilidad:", p.Visibility)
		if p.Description != "" {
			row("Descripción:", p.Description)
		}
		registry := st.Dim.Render("No")
		if p.ContainerRegistryEnabled {
			registry = st.Check.Render("Sí ✓")
		}
		row("Container Registry:", registry)
		row("Forks:", fmt.Sprintf("%d", p.ForksCount))
		row("Stars:", fmt.Sprintf("%d", p.StarsCount))
		row("Issues abiertos:", fmt.Sprintf("%d", p.OpenIssuesCount))

		b.WriteString("\n" + st.Subtitle.Render("  Ambientes:") + "\n")
		defaultEnvs := []string{"development", "quality", "pre-production", "main"}
		envMap := map[string]bool{}
		for _, e := range m.environments {
			envMap[e.Name] = true
		}
		var missing []string
		for _, d := range defaultEnvs {
			if !envMap[d] {
				missing = append(missing, d)
			}
		}
		if len(missing) == 0 && len(m.environments) > 0 {
			b.WriteString(st.Check.Render("  ✓ Todos los ambientes por defecto configurados\n"))
		} else if len(missing) > 0 {
			b.WriteString(st.Warn.Render(fmt.Sprintf("  ⚠ Faltantes: %s\n", strings.Join(missing, ", "))))
			b.WriteString(st.Dim.Render("  Presiona 'd' para crear los 4 por defecto\n"))
		} else {
			b.WriteString(st.Dim.Render("  Sin ambientes. Presiona 'd' para crear los 4 por defecto\n"))
		}
		b.WriteString("\n" + st.Dim.Render("  d crear ambientes por defecto    Enter / Esc volver"))

	case stepLoadEnvs:
		b.WriteString(fmt.Sprintf("  %s  Cargando ambientes...\n", m.spinner.View()))

	case stepRepoEnvs:
		b.WriteString(st.Subtitle.Render(fmt.Sprintf(
			"  🌍 Ambientes — %s   •   %d", m.selectedRepo.Path, len(m.environments))) + "\n")
		b.WriteString(sep + "\n")
		if len(m.environments) == 0 {
			b.WriteString(st.Dim.Render("  Sin ambientes. Presiona 'n' para crear\n"))
		} else {
			b.WriteString(st.Dim.Render(fmt.Sprintf(
				"  %-28s %-16s %s\n", "NOMBRE", "ESTADO", "URL EXTERNA")) + "\n")
			b.WriteString(st.Dim.Render("  "+strings.Repeat("─", max(m.width-15, 65))) + "\n")
			maxV := max(m.height-15, 3)
			start := 0
			if m.envCursor >= maxV {
				start = m.envCursor - maxV + 1
			}
			end := min(start+maxV, len(m.environments))
			for i, env := range m.environments[start:end] {
				idx := start + i
				cur := "  "
				if idx == m.envCursor {
					cur = st.Selected.Render("▶ ")
				}
				state := st.Dim.Render("○ offline")
				if env.State == "available" {
					state = st.Check.Render("● available")
				}
				url := env.ExternalURL
				if url == "" {
					url = st.Dim.Render("—")
				}
				b.WriteString(fmt.Sprintf("%s%-28s %-16s %s\n", cur, env.Name, state, url))
			}
			b.WriteString(st.Dim.Render("  " + strings.Repeat("─", max(m.width-15, 65)) + "\n"))
		}
		b.WriteString("\n" + st.Dim.Render("  ↑↓/jk navegar    n nuevo    ? editar    d eliminar    s sync    Esc volver"))

	case stepEnvEdit:
		title := "Nuevo ambiente"
		if m.envForm.EnvID > 0 {
			title = "Editar ambiente"
		}
		b.WriteString(st.Subtitle.Render("  🌍 "+title+" — "+m.selectedRepo.Path) + "\n")
		b.WriteString(sep + "\n\n")
		field := func(idx int, label string, inp textinput.Model) {
			cur := "  "
			if m.envForm.Focus == idx {
				cur = st.Selected.Render("▶ ")
			}
			b.WriteString(cur + st.InfoKey.Render(fmt.Sprintf("%-24s", label)) + inp.View() + "\n")
		}
		field(0, "Nombre:", m.envForm.Name)
		field(1, "External URL:", m.envForm.ExternalURL)
		b.WriteString("\n" + st.Dim.Render("  Tab/↑↓ navegar    Enter guardar    Esc cancelar"))

	case stepConfirmDeleteEnv:
		if m.envCursor < len(m.environments) {
			env := m.environments[m.envCursor]
			b.WriteString(st.Err.Render("  ⚠  ¿Eliminar ambiente?") + "\n\n")
			b.WriteString(fmt.Sprintf("  %s\n", st.Menu.Render(env.Name)))
			b.WriteString(fmt.Sprintf("  %s\n\n", st.Dim.Render("URL: "+env.ExternalURL)))
			b.WriteString("  " + st.Check.Render("[s]") + " confirmar    " + st.Dim.Render("[n]") + " cancelar")
		}

	case stepDeletingEnv:
		b.WriteString(fmt.Sprintf("  %s  Eliminando ambiente...\n", m.spinner.View()))

	case stepSavingEnv:
		title := "Creando ambiente..."
		if m.envForm.EnvID > 0 {
			title = "Guardando ambiente..."
		}
		b.WriteString(fmt.Sprintf("  %s  %s\n", m.spinner.View(), title))

	case stepRepoConfirmDelete:
		if m.selectedRepo == nil {
			break
		}
		b.WriteString(st.Err.Render("  ⚠  Eliminar repositorio permanentemente") + "\n\n")
		b.WriteString(fmt.Sprintf("  %s\n", st.Selected.Render(m.selectedRepo.PathWithNamespace)))
		b.WriteString(fmt.Sprintf("  %s\n\n", st.Dim.Render(fmt.Sprintf("ID: %d", m.selectedRepo.ID))))
		b.WriteString(st.Warn.Render("  Esta acción eliminará el repositorio y TODO su historial.") + "\n")
		b.WriteString(st.Warn.Render("  No se puede deshacer.") + "\n\n")
		b.WriteString("  " + st.Check.Render("[s]") + " confirmar eliminar    " + st.Dim.Render("[n]") + " cancelar")

	case stepConfirmBackup:
		if m.selectedRepo == nil {
			break
		}
		b.WriteString(st.Subtitle.Render("  ¿Desea hacer un backup antes de eliminar?") + "\n\n")
		b.WriteString(fmt.Sprintf("  Repositorio: %s\n\n", st.Selected.Render(m.selectedRepo.PathWithNamespace)))
		b.WriteString(st.Dim.Render("  Se clonará el repositorio completo en la carpeta backups/") + "\n\n")
		b.WriteString("  " + st.Check.Render("[s]") + " backup y eliminar    " +
			st.Warn.Render("[n]") + " eliminar sin backup    " +
			st.Dim.Render("[Esc]") + " cancelar")

	case stepBackingUp:
		b.WriteString(fmt.Sprintf("  %s  Creando backup...\n", m.spinner.View()))

	case stepDeletingRepo:
		b.WriteString(fmt.Sprintf("  %s  Eliminando repositorio...\n", m.spinner.View()))

	case stepDone:
		b.WriteString(st.Check.Render("  ✅ Repositorio eliminado") + "\n\n")
		if m.selectedRepo != nil {
			b.WriteString(fmt.Sprintf("  %s\n\n", st.Dim.Render(m.selectedRepo.PathWithNamespace)))
		}
		if m.backupPath != "" {
			b.WriteString(st.Check.Render("  Backup guardado en:") + "\n")
			b.WriteString(fmt.Sprintf("  %s\n\n", st.Menu.Render(m.backupPath)))
		}
		b.WriteString("\n" + st.Dim.Render("  Enter / Esc para volver al menú"))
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
