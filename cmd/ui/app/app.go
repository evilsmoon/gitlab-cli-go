// Package app implementa el modelo raíz de la aplicación TUI gl-migrate.
// Coordina la navegación entre pantallas usando mensajes Bubbletea.
package app

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	zone "github.com/lrstanley/bubblezone"

	st "gl-migrate/cmd/ui/atoms/styles"
	"gl-migrate/cmd/ui/screens/civars"
	"gl-migrate/cmd/ui/screens/cleanup"
	"gl-migrate/cmd/ui/screens/config"
	"gl-migrate/cmd/ui/screens/menu"
	"gl-migrate/cmd/ui/screens/migratevars"
	"gl-migrate/cmd/ui/screens/migration"
	"gl-migrate/cmd/ui/screens/repos"
	"gl-migrate/internal/mailer"
	"gl-migrate/internal/store"
)

// Model es el estado raíz de la aplicación.
type Model struct {
	screen Screen
	prog   *tea.Program
	sep    string

	// credenciales leídas del .env / pantalla de configuración
	originURL   string
	originToken string
	destURL     string
	destToken   string
	smtpCfg     mailer.Config

	configDefaults [4]string
	pendingAction  int // acción que espera a que termine config

	// sub-modelos de pantallas activas
	menuModel        menu.Model
	configModel      config.Model
	migrationModel   migration.Model
	reposModel       repos.Model
	civarsModel      civars.Model
	migrateVarsModel migratevars.Model
	cleanupModel     cleanup.Model

	// estado global de spinner y DB
	spinner spinner.Model
	db      *store.Store

	width, height int
}

func (m Model) Init() tea.Cmd { return nil }

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil

	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			return m, tea.Quit
		}

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd
	}

	switch m.screen {
	case ScreenMenu:
		return m.updateMenu(msg)
	case ScreenConfig:
		return m.updateConfig(msg)
	case ScreenMigration:
		return m.updateMigration(msg)
	case ScreenRepos:
		return m.updateRepos(msg)
	case ScreenCIVars:
		return m.updateCIVars(msg)
	case ScreenMigrateVars:
		return m.updateMigrateVars(msg)
	case ScreenCleanup:
		return m.updateCleanup(msg)
	}
	return m, nil
}

// ── Menu ─────────────────────────────────────────────────────────────────────

func (m Model) updateMenu(msg tea.Msg) (tea.Model, tea.Cmd) {
	if action, ok := msg.(menu.ActionMsg); ok {
		switch action.Action {
		case ActionQuit:
			return m, tea.Quit
		case ActionConfig:
			// El usuario quiere cambiar credenciales manualmente
			m.pendingAction = ActionConfig
			m.configModel = config.New(ActionConfig, config.Defaults{GitLab: m.configDefaults, SMTP: m.smtpCfg})
			m.screen = ScreenConfig
			return m, nil
		default:
			// Lanzar directamente la pantalla, sin pasar por config
			return m.launchScreen(action.Action)
		}
	}
	var cmd tea.Cmd
	m.menuModel, cmd = m.menuModel.Update(msg)
	return m, cmd
}

// ── Config ────────────────────────────────────────────────────────────────────

func (m Model) updateConfig(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(config.BackMsg); ok {
		// Si ya hay credenciales, ESC vuelve al menú; si no, no hace nada (setup inicial)
		if m.hasCredentials() {
			m.screen = ScreenMenu
		}
		return m, nil
	}
	if done, ok := msg.(config.DoneMsg); ok {
		m.originURL = done.OriginURL
		m.originToken = done.OriginToken
		m.destURL = done.DestURL
		m.destToken = done.DestToken
		m.smtpCfg = done.SMTP
		m.configDefaults = [4]string{done.OriginURL, done.OriginToken, done.DestURL, done.DestToken}
		// Persistir en .env para no pedirlas de nuevo
		saveEnv(".env", m.configDefaults, m.smtpCfg)
		// Si viene de "Cambiar configuración", volver al menú
		if m.pendingAction == ActionConfig || m.pendingAction == -1 {
			m.screen = ScreenMenu
			return m, nil
		}
		return m.launchScreen(done.Action)
	}
	var cmd tea.Cmd
	m.configModel, cmd = m.configModel.Update(msg)
	return m, cmd
}

func (m Model) launchScreen(action int) (tea.Model, tea.Cmd) {
	originClient, destClient := m.buildClients()
	switch action {
	case ActionMigrateRepos:
		m.migrationModel = migration.New(migration.Config{
			OriginClient: originClient,
			DestClient:   destClient,
			OriginHost:   m.originURL,
			OriginToken:  m.originToken,
			DestHost:     m.destURL,
			DestToken:    m.destToken,
			LogFn:        m.makeLogFn(),
		})
		m.screen = ScreenMigration
		return m, m.migrationModel.Init()

	case ActionManageRepos:
		m.reposModel = repos.New(repos.Config{
			Action:       action,
			OriginClient: originClient,
			DestClient:   destClient,
			OriginURL:    m.originURL,
			DestURL:      m.destURL,
			DB:           m.db,
			SMTP:         m.smtpCfg,
		})
		m.screen = ScreenRepos
		return m, m.reposModel.Init()

	case ActionCIVars:
		m.civarsModel = civars.New(civars.Config{
			OriginClient: originClient,
			DestClient:   destClient,
			DB:           m.db,
			OriginURL:    m.originURL,
			DestURL:      m.destURL,
			BackTo:       civars.BackToMenu,
		})
		m.screen = ScreenCIVars
		return m, m.civarsModel.Init()

	case ActionMigrateVars:
		m.migrateVarsModel = migratevars.New(migratevars.Config{
			OriginClient: originClient,
			DestClient:   destClient,
			OriginURL:    m.originURL,
			DestURL:      m.destURL,
		})
		m.screen = ScreenMigrateVars
		return m, m.migrateVarsModel.Init()

	case ActionCleanup:
		m.cleanupModel = cleanup.New(cleanup.Config{
			OriginClient: originClient,
			DestClient:   destClient,
			OriginURL:    m.originURL,
			DestURL:      m.destURL,
		})
		m.screen = ScreenCleanup
		return m, m.cleanupModel.Init()
	}
	return m, nil
}

// ── Migration ─────────────────────────────────────────────────────────────────

func (m Model) updateMigration(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(migration.DoneMsg); ok {
		m.screen = ScreenMenu
		return m, nil
	}
	var cmd tea.Cmd
	m.migrationModel, cmd = m.migrationModel.Update(msg)
	return m, cmd
}

// ── Repos ─────────────────────────────────────────────────────────────────────

func (m Model) updateRepos(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(repos.DoneMsg); ok {
		m.screen = ScreenMenu
		return m, nil
	}
	if show, ok := msg.(repos.ShowCIVarsMsg); ok {
		return m.openCIVarsFromRepos(show)
	}
	var cmd tea.Cmd
	m.reposModel, cmd = m.reposModel.Update(msg)
	return m, cmd
}

func (m Model) openCIVarsFromRepos(show repos.ShowCIVarsMsg) (tea.Model, tea.Cmd) {
	m.civarsModel = civars.New(civars.Config{
		OriginClient:  show.OriginClient,
		DestClient:    show.DestClient,
		DB:            m.db,
		OriginURL:     m.originURL,
		DestURL:       m.destURL,
		PreloadedRepo: show.Repo,
		ServerChoice:  show.ServerChoice,
		ServerURL:     show.ServerURL,
		BackTo:        civars.BackToRepos,
	})
	m.screen = ScreenCIVars
	return m, m.civarsModel.Init()
}

// ── CI Vars ───────────────────────────────────────────────────────────────────

func (m Model) updateCIVars(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(civars.DoneMsg); ok {
		m.screen = ScreenMenu
		return m, nil
	}
	if _, ok := msg.(civars.BackToReposMsg); ok {
		m.screen = ScreenRepos
		return m, nil
	}
	var cmd tea.Cmd
	m.civarsModel, cmd = m.civarsModel.Update(msg)
	return m, cmd
}

// ── Migrate Vars ──────────────────────────────────────────────────────────────

func (m Model) updateMigrateVars(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(migratevars.DoneMsg); ok {
		m.screen = ScreenMenu
		return m, nil
	}
	var cmd tea.Cmd
	m.migrateVarsModel, cmd = m.migrateVarsModel.Update(msg)
	return m, cmd
}

// ── Cleanup ───────────────────────────────────────────────────────────────────

func (m Model) updateCleanup(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(cleanup.DoneMsg); ok {
		m.screen = ScreenMenu
		return m, nil
	}
	var cmd tea.Cmd
	m.cleanupModel, cmd = m.cleanupModel.Update(msg)
	return m, cmd
}

// ── View ──────────────────────────────────────────────────────────────────────

func (m Model) View() string {
	var b strings.Builder

	w := m.width
	if w < 40 {
		w = 80
	}
	sep := strings.Repeat("─", w-4)

	originLabel := m.originURL
	if originLabel == "" {
		originLabel = st.Warn.Render("(no configurado)")
	}
	destLabel := m.destURL
	if destLabel == "" {
		destLabel = st.Warn.Render("(no configurado)")
	}
	b.WriteString(st.Title.Render("  gl-migrate") + "  " +
		st.Dim.Render(fmt.Sprintf("origin: %s  •  dest: %s", originLabel, destLabel)) + "\n")
	b.WriteString(sep + "\n")

	switch m.screen {
	case ScreenMenu:
		b.WriteString(m.menuModel.View(sep))
	case ScreenConfig:
		b.WriteString(m.configModel.View())
	case ScreenMigration:
		b.WriteString(m.migrationModel.View(sep))
	case ScreenRepos:
		b.WriteString(m.reposModel.View(sep))
	case ScreenCIVars:
		b.WriteString(m.civarsModel.View(sep))
	case ScreenMigrateVars:
		b.WriteString(m.migrateVarsModel.View(sep))
	case ScreenCleanup:
		b.WriteString(m.cleanupModel.View(sep))
	}

	return zone.Scan(b.String())
}
