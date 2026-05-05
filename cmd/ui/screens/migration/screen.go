// Package migration implementa el flujo completo de migración de repositorios entre servidores GitLab.
//
// Flujo interno:
//   stepSelectOriginGroup → stepLoadRepos → stepSelectRepos →
//   stepLoadDestGroups → stepSelectDestGroup → stepFinalReview →
//   stepCheckingExisting → stepConfirmExisting → stepMigrating → stepDone
package migration

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	st "gl-migrate/cmd/ui/atoms/styles"
	"gl-migrate/cmd/ui/molecules/autocomplete"
	"gl-migrate/internal/api"
	"gl-migrate/internal/migrator"
)

var (
	requiredBranches = []string{"main", "quality", "pre-production", "development"}
	extraBranches    = []string{"develop", "staging"}
)

// LogMsg es enviado por el callback de log durante la migración en tiempo real.
type LogMsg string

// DoneMsg indica al padre que la pantalla terminó y debe volver al menú.
type DoneMsg struct{}

type localStep int

const (
	stepSelectOriginGroup localStep = iota
	stepLoadRepos
	stepSelectRepos
	stepEditRepoName
	stepLoadDestGroups
	stepSelectDestGroup
	stepFinalReview
	stepMigrationOptions
	stepCheckingExisting
	stepConfirmExisting
	stepMigrating
	stepDone
	stepConfirmDeleteOrigin
	stepConfirmBackupOrigin
	stepBackingUpOrigin
	stepDeletingOrigin
	stepEmailPreview
)

// Config contiene las dependencias inyectadas por el padre.
type Config struct {
	OriginClient *api.Client
	DestClient   *api.Client
	OriginHost   string
	OriginToken  string
	DestHost     string
	DestToken    string
	LogFn        func(string)
}

type repoRow struct {
	project  api.Project
	newName  string
	nameErr  error
	selected bool
}

type existingItem struct {
	originRepo, destName string
	originBranches       []string
	destBranches         []string
	exists               bool
}

// mensajes internos de la pantalla
type groupsLoadedMsg struct {
	groups   []api.Group
	isOrigin bool
	err      error
}
type reposLoadedMsg struct {
	projects []api.Project
	err      error
}
type existingCheckedMsg struct{ queue []existingItem }
type migrationDoneMsg struct{ results []migrator.RepoResult }
type backupOriginDoneMsg struct {
	paths []string
	err   error
}
type deleteOriginDoneMsg struct {
	deleted int
	errors  []string
}
type emailCopiedMsg struct{}

// Model es el estado completo de la pantalla de migración.
type Model struct {
	step localStep
	cfg  Config

	originAC       autocomplete.Model
	destAC         autocomplete.Model
	selectedOrigin *api.Group
	selectedDest   *api.Group

	repos      []repoRow
	repoCursor int
	finalRepos []int

	existingQueue []existingItem
	existingIdx   int
	logs          []string
	results       []migrator.RepoResult

	backupPaths  []string
	deleteErrors []string
	deletedCount int

	emailCopied  bool
	emailScroll  int

	// Opciones del paso stepMigrationOptions
	optDoBackup     bool
	optMigrateEnvs  bool
	optMigrateVars  bool
	optProtect      bool
	optCursor       int

	// Edición manual de nombre destino (stepEditRepoName)
	nameInput  textinput.Model
	editingIdx int

	spinner spinner.Model
	height  int
}

// New crea la pantalla de migración lista para iniciar con los grupos de origen.
func New(cfg Config) Model {
	s := spinner.New()
	s.Spinner = spinner.Dot
	return Model{
		step:           stepSelectOriginGroup,
		cfg:            cfg,
		originAC:       autocomplete.New(),
		destAC:         autocomplete.New(),
		spinner:        s,
		optDoBackup:    true,
		optMigrateEnvs: true,
		optMigrateVars: true,
		optProtect:     true,
		editingIdx:     -1,
	}
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(m.spinner.Tick, cmdLoadGroups(m.cfg.OriginClient, true))
}

func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	// Propagar TODOS los mensajes al input activo
	var inputCmd tea.Cmd
	switch m.step {
	case stepSelectOriginGroup:
		inputCmd = m.originAC.UpdateInput(msg)
	case stepSelectDestGroup:
		inputCmd = m.destAC.UpdateInput(msg)
	case stepEditRepoName:
		var cmd tea.Cmd
		m.nameInput, cmd = m.nameInput.Update(msg)
		inputCmd = cmd
	}

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.height = msg.Height
		return m, inputCmd

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, tea.Batch(inputCmd, cmd)

	case LogMsg:
		m.logs = append(m.logs, string(msg))
		return m, nil

	case groupsLoadedMsg:
		if msg.err != nil {
			return m, nil
		}
		if msg.isOrigin {
			m.originAC = autocomplete.New()
			m.originAC.SetGroups(msg.groups)
			m.step = stepSelectOriginGroup
		} else {
			m.destAC = autocomplete.New()
			m.destAC.SetGroups(msg.groups)
			m.step = stepSelectDestGroup
		}
		return m, textinput.Blink

	case reposLoadedMsg:
		if msg.err != nil {
			return m, nil
		}
		m.repos = make([]repoRow, len(msg.projects))
		for i, p := range msg.projects {
			nn, err := migrator.NewRepoName(p.Path)
			m.repos[i] = repoRow{project: p, newName: nn, nameErr: err}
		}
		m.step = stepSelectRepos
		return m, nil

	case existingCheckedMsg:
		m.existingQueue = msg.queue
		m.existingIdx = 0
		if len(m.existingQueue) == 0 {
			m.step = stepMigrating
			return m, tea.Batch(m.spinner.Tick, m.cmdRunMigration())
		}
		m.step = stepConfirmExisting
		return m, nil

	case migrationDoneMsg:
		m.results = msg.results
		m.step = stepDone
		return m, nil

	case backupOriginDoneMsg:
		if msg.err != nil {
			// backup falló pero continuamos con la eliminación
			m.deleteErrors = append(m.deleteErrors, "backup: "+msg.err.Error())
		} else {
			m.backupPaths = msg.paths
		}
		m.step = stepDeletingOrigin
		return m, tea.Batch(m.spinner.Tick, m.cmdDeleteOriginRepos())

	case deleteOriginDoneMsg:
		m.deletedCount = msg.deleted
		m.deleteErrors = append(m.deleteErrors, msg.errors...)
		m.step = stepDone
		return m, nil

	case emailCopiedMsg:
		m.emailCopied = true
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
	case stepSelectOriginGroup:
		switch k {
		case "up":
			m.originAC.Up()
		case "down":
			m.originAC.Down()
		case "esc":
			return m, emit(DoneMsg{})
		case "enter":
			g := m.originAC.Selected()
			if g == nil {
				return m, nil
			}
			m.selectedOrigin = g
			m.step = stepLoadRepos
			return m, tea.Batch(m.spinner.Tick, cmdLoadRepos(m.cfg.OriginClient, g.ID))
		}

	case stepSelectRepos:
		switch k {
		case "up", "k":
			if m.repoCursor > 0 {
				m.repoCursor--
			}
		case "down", "j":
			if m.repoCursor < len(m.repos)-1 {
				m.repoCursor++
			}
		case " ":
			if m.repos[m.repoCursor].nameErr == nil {
				m.repos[m.repoCursor].selected = !m.repos[m.repoCursor].selected
			}
		case "a":
			allSel := true
			for _, r := range m.repos {
				if r.nameErr == nil && !r.selected {
					allSel = false
					break
				}
			}
			for i := range m.repos {
				if m.repos[i].nameErr == nil {
					m.repos[i].selected = !allSel
				}
			}
		case "e":
			if len(m.repos) == 0 {
				return m, nil
			}
			r := m.repos[m.repoCursor]
			seed := r.newName
			if seed == "" {
				seed = migrator.CamelizeName(r.project.Path)
			}
			ti := textinput.New()
			ti.Placeholder = "NombreEnCamelCase"
			ti.CharLimit = 100
			ti.Width = 50
			ti.SetValue(seed)
			ti.Focus()
			m.nameInput = ti
			m.editingIdx = m.repoCursor
			m.step = stepEditRepoName
			return m, textinput.Blink
		case "esc":
			m.step = stepSelectOriginGroup
			return m, textinput.Blink
		case "enter":
			if m.countSelected() == 0 {
				return m, nil
			}
			m.step = stepLoadDestGroups
			return m, tea.Batch(m.spinner.Tick, cmdLoadGroups(m.cfg.DestClient, false))
		}

	case stepEditRepoName:
		switch k {
		case "enter":
			v := strings.TrimSpace(m.nameInput.Value())
			if v == "" {
				return m, nil
			}
			if m.editingIdx >= 0 && m.editingIdx < len(m.repos) {
				m.repos[m.editingIdx].newName = v
				m.repos[m.editingIdx].nameErr = nil
			}
			m.nameInput.Blur()
			m.editingIdx = -1
			m.step = stepSelectRepos
		case "esc":
			m.nameInput.Blur()
			m.editingIdx = -1
			m.step = stepSelectRepos
		}

	case stepSelectDestGroup:
		switch k {
		case "up":
			m.destAC.Up()
		case "down":
			m.destAC.Down()
		case "esc":
			m.step = stepSelectRepos
		case "enter":
			g := m.destAC.Selected()
			if g == nil {
				return m, nil
			}
			m.selectedDest = g
			m.finalRepos = nil
			for i, r := range m.repos {
				if r.selected && r.nameErr == nil {
					m.finalRepos = append(m.finalRepos, i)
				}
			}
			m.repoCursor = 0
			m.step = stepFinalReview
		}

	case stepFinalReview:
		switch k {
		case "up", "k":
			if m.repoCursor > 0 {
				m.repoCursor--
			}
		case "down", "j":
			if m.repoCursor < len(m.finalRepos)-1 {
				m.repoCursor++
			}
		case " ":
			if m.repoCursor < len(m.finalRepos) {
				idx := m.finalRepos[m.repoCursor]
				m.repos[idx].selected = !m.repos[idx].selected
			}
		case "esc":
			m.repoCursor = 0
			m.step = stepSelectDestGroup
			return m, textinput.Blink
		case "enter":
			if m.countSelected() == 0 {
				return m, nil
			}
			m.optCursor = 0
			m.step = stepMigrationOptions
			return m, nil
		}

	case stepMigrationOptions:
		switch k {
		case "up", "k":
			if m.optCursor > 0 {
				m.optCursor--
			}
		case "down", "j":
			if m.optCursor < 3 {
				m.optCursor++
			}
		case " ":
			switch m.optCursor {
			case 0:
				m.optDoBackup = !m.optDoBackup
			case 1:
				m.optMigrateEnvs = !m.optMigrateEnvs
			case 2:
				m.optMigrateVars = !m.optMigrateVars
			case 3:
				m.optProtect = !m.optProtect
			}
		case "esc":
			m.step = stepFinalReview
		case "enter":
			m.step = stepMigrating
			return m, tea.Batch(m.spinner.Tick, m.cmdRunMigration())
		}

	case stepConfirmExisting:
		switch strings.ToLower(k) {
		case "esc":
			m.existingIdx = 0
			m.repoCursor = 0
			m.step = stepFinalReview
		case "enter", "s", "y", "l", "m":
			m.existingIdx++
		case "n":
			repo := m.existingQueue[m.existingIdx].originRepo
			for i := range m.repos {
				if m.repos[i].project.Path == repo {
					m.repos[i].selected = false
				}
			}
			m.existingIdx++
		}
		if m.existingIdx >= len(m.existingQueue) {
			if m.countSelected() == 0 {
				m.existingIdx = 0
				m.step = stepFinalReview
				return m, nil
			}
			m.step = stepMigrating
			return m, tea.Batch(m.spinner.Tick, m.cmdRunMigration())
		}

	case stepDone:
		switch k {
		case "c", "C":
			if len(m.results) > 0 {
				m.emailCopied = false
				m.emailScroll = 0
				m.step = stepEmailPreview
			}
		case "d", "D":
			if m.selectedOrigin != nil && m.countSelected() > 0 {
				m.step = stepConfirmDeleteOrigin
			}
		case "enter", "esc", "q":
			return m, emit(DoneMsg{})
		}

	case stepEmailPreview:
		switch k {
		case "c", "C":
			email := m.generateMigrationEmail()
			return m, cmdCopyToClipboard(email)
		case "up", "k":
			if m.emailScroll > 0 {
				m.emailScroll--
			}
		case "down", "j":
			m.emailScroll++
		case "esc", "q":
			m.emailCopied = false
			m.step = stepDone
		}

	case stepConfirmDeleteOrigin:
		switch strings.ToLower(k) {
		case "s", "y":
			m.step = stepConfirmBackupOrigin
		case "n", "esc", "enter":
			return m, emit(DoneMsg{})
		}

	case stepConfirmBackupOrigin:
		switch strings.ToLower(k) {
		case "s", "y":
			m.step = stepBackingUpOrigin
			return m, tea.Batch(m.spinner.Tick, m.cmdBackupOriginRepos())
		case "n":
			m.step = stepDeletingOrigin
			return m, tea.Batch(m.spinner.Tick, m.cmdDeleteOriginRepos())
		case "esc":
			m.step = stepDone
		}
	}

	return m, nil
}

// View renderiza la pantalla actual de la migración.
func (m Model) View(sep string) string {
	var b strings.Builder

	switch m.step {
	case stepSelectOriginGroup:
		b.WriteString(m.originAC.View("Grupo ORIGEN"))

	case stepLoadRepos:
		b.WriteString(fmt.Sprintf("  %s  Cargando repos de %s...\n", m.spinner.View(), m.selectedOrigin.FullPath))

	case stepSelectRepos:
		sel := m.countSelected()
		b.WriteString(st.Subtitle.Render(fmt.Sprintf(
			"  %s   •   %d repos   •   %d seleccionados",
			m.selectedOrigin.FullPath, len(m.repos), sel)) + "\n\n")
		maxV := max(m.height-10, 5)
		start := 0
		if m.repoCursor >= maxV {
			start = m.repoCursor - maxV + 1
		}
		end := min(start+maxV, len(m.repos))
		for i, r := range m.repos[start:end] {
			idx := start + i
			cur := "  "
			if idx == m.repoCursor {
				cur = st.Selected.Render("▶ ")
			}
			chk := st.Dim.Render("[ ]")
			if r.selected {
				chk = st.Check.Render("[✓]")
			}
			name := st.Err.Render("(patrón desconocido)")
			if r.nameErr == nil {
				name = st.Dim.Render("→ " + r.newName)
			}
			b.WriteString(fmt.Sprintf("%s%s  %-38s %s\n", cur, chk, r.project.Path, name))
		}
		b.WriteString("\n" + st.Dim.Render("  ↑↓/jk    Espacio seleccionar    a todo/nada    e editar nombre    Enter continuar    Esc volver"))

	case stepEditRepoName:
		if m.editingIdx < 0 || m.editingIdx >= len(m.repos) {
			break
		}
		r := m.repos[m.editingIdx]
		b.WriteString(st.Subtitle.Render("  ✎  Nombre destino para "+r.project.Path) + "\n\n")
		if r.nameErr != nil {
			b.WriteString(st.Warn.Render("  Patrón no reconocido — escribe manualmente el nombre destino.") + "\n\n")
		} else {
			b.WriteString(st.Dim.Render("  Sobrescribir el nombre destino sugerido.") + "\n\n")
		}
		b.WriteString("  " + m.nameInput.View() + "\n\n")
		b.WriteString(st.Dim.Render("  Enter guardar    Esc cancelar"))

	case stepLoadDestGroups:
		b.WriteString(fmt.Sprintf("  %s  Cargando grupos destino...\n", m.spinner.View()))

	case stepSelectDestGroup:
		b.WriteString(m.destAC.View("Grupo DESTINO"))
		b.WriteString("\n" + st.Dim.Render("  Esc volver"))

	case stepFinalReview:
		sel := m.countSelected()
		b.WriteString(st.Subtitle.Render(fmt.Sprintf(
			"  Revisión final   •   %d de %d para migrar", sel, len(m.finalRepos))) + "\n")
		b.WriteString(st.Dim.Render(fmt.Sprintf("  %s  →→  %s",
			m.selectedOrigin.FullPath, m.selectedDest.FullPath)) + "\n\n")
		maxV := max(m.height-12, 5)
		start := 0
		if m.repoCursor >= maxV {
			start = m.repoCursor - maxV + 1
		}
		end := min(start+maxV, len(m.finalRepos))
		for i, idx := range m.finalRepos[start:end] {
			r := m.repos[idx]
			pos := start + i
			cur := "  "
			if pos == m.repoCursor {
				cur = st.Selected.Render("▶ ")
			}
			chk := st.Err.Render("[ ]")
			if r.selected {
				chk = st.Check.Render("[✓]")
			}
			b.WriteString(fmt.Sprintf("%s%s  %-38s → %s\n", cur, chk, r.project.Path, r.newName))
		}
		b.WriteString("\n" + st.Dim.Render("  ↑↓/jk    Espacio marcar/desmarcar    Enter continuar    Esc volver"))

	case stepMigrationOptions:
		b.WriteString(st.Subtitle.Render("  Opciones de migración") + "\n")
		b.WriteString(st.Dim.Render(fmt.Sprintf("  %d repo(s) seleccionados", m.countSelected())) + "\n\n")
		opts := []struct {
			on    bool
			label string
			hint  string
		}{
			{m.optDoBackup, "Crear backup del origen (con README de recuperación)", "git clone --mirror → backups/"},
			{m.optMigrateEnvs, "Migrar environments al destino", "GET/POST /projects/:id/environments"},
			{m.optMigrateVars, "Migrar variables CI/CD al destino", "incluye environment_scope; hidden se omiten"},
			{m.optProtect, "Proteger ramas tras migrar", strings.Join(requiredBranches, ", ")},
		}
		for i, o := range opts {
			cur := "  "
			if i == m.optCursor {
				cur = st.Selected.Render("▶ ")
			}
			chk := st.Dim.Render("[ ]")
			if o.on {
				chk = st.Check.Render("[✓]")
			}
			b.WriteString(fmt.Sprintf("%s%s  %s\n", cur, chk, o.label))
			b.WriteString(st.Dim.Render(fmt.Sprintf("        %s", o.hint)) + "\n")
		}
		b.WriteString("\n" + st.Dim.Render("  ↑↓/jk navegar    Espacio toggle    Enter iniciar migración    Esc volver"))

	case stepCheckingExisting:
		b.WriteString(fmt.Sprintf("  %s  Cargando detalle de ramas...\n", m.spinner.View()))

	case stepConfirmExisting:
		b.WriteString(viewConfirmExisting(m))

	case stepMigrating:
		b.WriteString(fmt.Sprintf("  %s  Migrando...\n\n", m.spinner.View()))
		maxL := max(m.height-8, 5)
		start := 0
		if len(m.logs) > maxL {
			start = len(m.logs) - maxL
		}
		for _, line := range m.logs[start:] {
			b.WriteString("  " + line + "\n")
		}

	case stepDone:
		b.WriteString(st.Check.Render("  ✅ Migración completada") + "\n\n")
		okC, warnC, failC := 0, 0, 0
		for _, r := range m.results {
			switch {
			case r.Err != nil:
				failC++
				b.WriteString(st.Err.Render(fmt.Sprintf("  ❌  %-35s %v", r.OriginName, r.Err)) + "\n")
			case len(r.MissingBranches) > 0:
				warnC++
				b.WriteString(st.Warn.Render(fmt.Sprintf("  ⚠   %-35s → %-30s (faltaban: %s)",
					r.OriginName, r.DestName, strings.Join(r.MissingBranches, ", "))) + "\n")
			default:
				okC++
				b.WriteString(st.Check.Render(fmt.Sprintf("  ✓   %-35s → %s", r.OriginName, r.DestName)) + "\n")
			}
			var extras []string
			if r.EnvsCreated > 0 {
				extras = append(extras, fmt.Sprintf("%d env", r.EnvsCreated))
			}
			if r.VarsCreated > 0 {
				extras = append(extras, fmt.Sprintf("%d var", r.VarsCreated))
			}
			if len(r.BranchesLocked) > 0 {
				extras = append(extras, fmt.Sprintf("🔒 %s", strings.Join(r.BranchesLocked, ",")))
			}
			if r.BackupPath != "" {
				extras = append(extras, "💾 backup")
			}
			if len(extras) > 0 {
				b.WriteString(st.Dim.Render(fmt.Sprintf("        %s", strings.Join(extras, " · "))) + "\n")
			}
		}
		b.WriteString(fmt.Sprintf("\n  %s   %s   %s\n",
			st.Check.Render(fmt.Sprintf("✅ %d ok", okC)),
			st.Warn.Render(fmt.Sprintf("⚠  %d advertencias", warnC)),
			st.Err.Render(fmt.Sprintf("❌ %d fallidos", failC))))
		if m.deletedCount > 0 {
			b.WriteString(st.Warn.Render(fmt.Sprintf("\n  🗑  %d repo(s) de origen eliminados", m.deletedCount)) + "\n")
		}
		if len(m.backupPaths) > 0 {
			b.WriteString(st.Check.Render(fmt.Sprintf("  Backups guardados en backups/ (%d archivos)", len(m.backupPaths))) + "\n")
		}
		if len(m.deleteErrors) > 0 {
			for _, e := range m.deleteErrors {
				b.WriteString(st.Err.Render("  ⚠  "+e) + "\n")
			}
		}
		hint := "  Enter / Esc volver al menú    c correo para el equipo"
		if m.selectedOrigin != nil && m.countSelected() > 0 && m.deletedCount == 0 {
			hint += "    d eliminar repos de origen"
		}
		b.WriteString("\n" + st.Dim.Render(hint))

	case stepConfirmDeleteOrigin:
		n := m.countSelected()
		b.WriteString(st.Err.Render("  ⚠  Eliminar repos de ORIGEN después de migrar") + "\n\n")
		b.WriteString(fmt.Sprintf("  Se eliminarán %s del servidor origen.\n\n",
			st.Selected.Render(fmt.Sprintf("%d repositorio(s)", n))))
		for _, r := range m.repos {
			if r.selected && r.nameErr == nil {
				b.WriteString(fmt.Sprintf("    %s\n", st.Dim.Render("• "+r.project.PathWithNamespace)))
			}
		}
		b.WriteString("\n" + st.Warn.Render("  Esta acción no se puede deshacer.") + "\n\n")
		b.WriteString("  " + st.Check.Render("[s]") + " confirmar    " + st.Dim.Render("[n/Esc]") + " cancelar")

	case stepConfirmBackupOrigin:
		b.WriteString(st.Subtitle.Render("  ¿Crear backup de los repos antes de eliminar?") + "\n\n")
		b.WriteString(st.Dim.Render("  Se clonará cada repo con --mirror en la carpeta backups/") + "\n\n")
		b.WriteString("  " + st.Check.Render("[s]") + " backup y eliminar    " +
			st.Warn.Render("[n]") + " eliminar sin backup    " +
			st.Dim.Render("[Esc]") + " cancelar")

	case stepBackingUpOrigin:
		b.WriteString(fmt.Sprintf("  %s  Creando backups...\n", m.spinner.View()))

	case stepDeletingOrigin:
		b.WriteString(fmt.Sprintf("  %s  Eliminando repos de origen...\n", m.spinner.View()))

	case stepEmailPreview:
		title := "  ✉  Correo para el equipo — cambio de remote"
		b.WriteString(st.Subtitle.Render(title) + "\n")
		b.WriteString(st.Dim.Render("  Copia este mensaje y envíalo a los desarrolladores de cada repo.") + "\n")
		b.WriteString(st.Dim.Render(strings.Repeat("─", 72)) + "\n\n")

		lines := strings.Split(m.generateMigrationEmail(), "\n")
		maxLines := max(m.height-10, 8)
		start := m.emailScroll
		if start > len(lines)-maxLines {
			start = max(0, len(lines)-maxLines)
		}
		end := start + maxLines
		if end > len(lines) {
			end = len(lines)
		}
		for _, line := range lines[start:end] {
			b.WriteString("  " + line + "\n")
		}

		b.WriteString("\n" + st.Dim.Render(strings.Repeat("─", 72)) + "\n")
		if m.emailCopied {
			b.WriteString(st.Check.Render("  ✓ ¡Copiado al portapapeles!") + "\n")
		}
		b.WriteString(st.Dim.Render("  c copiar    ↑↓/jk scroll    Esc volver"))
	}

	return b.String()
}

func viewConfirmExisting(m Model) string {
	var b strings.Builder
	if m.existingIdx >= len(m.existingQueue) {
		return ""
	}
	curr := m.existingQueue[m.existingIdx]
	if curr.exists {
		b.WriteString(st.Warn.Render("  ⚠  Repo ya existe en destino") + "\n")
	} else {
		b.WriteString(st.Check.Render("  ✨  Repo nuevo — se creará") + "\n")
	}
	b.WriteString(fmt.Sprintf("  %s  →  %s\n\n",
		st.Selected.Render(curr.originRepo), st.Selected.Render(curr.destName)))

	originSet := make(map[string]bool)
	for _, br := range curr.originBranches {
		originSet[br] = true
	}
	all := make([]string, 0, len(requiredBranches)+len(extraBranches))
	all = append(all, requiredBranches...)
	all = append(all, extraBranches...)
	willMigrate := make(map[string]bool)
	for _, br := range all {
		if originSet[br] {
			willMigrate[br] = true
		}
	}

	b.WriteString(st.Subtitle.Render("  Ramas en ORIGEN:") + "\n")
	for _, br := range curr.originBranches {
		icon := st.Dim.Render("  •")
		if willMigrate[br] {
			icon = st.Check.Render("  ✓")
		}
		b.WriteString(fmt.Sprintf("%s %s\n", icon, br))
	}
	var missing []string
	for _, req := range requiredBranches {
		if !originSet[req] {
			missing = append(missing, req)
		}
	}
	for _, m2 := range missing {
		b.WriteString(st.Warn.Render(fmt.Sprintf("  ✗ %s (requerida, ausente)", m2)) + "\n")
	}

	if curr.exists {
		b.WriteString("\n" + st.Subtitle.Render("  Ramas en DESTINO (actuales):") + "\n")
		var toRemove []string
		var toAdd []string
		for _, br := range curr.destBranches {
			icon := st.Err.Render("  ✗")
			if willMigrate[br] {
				icon = st.Check.Render("  ✓")
			} else {
				toRemove = append(toRemove, br)
			}
			b.WriteString(fmt.Sprintf("%s %s\n", icon, br))
		}
		for br := range willMigrate {
			toAdd = append(toAdd, br)
		}
		_ = toAdd
		b.WriteString("\n")
		if len(toRemove) > 0 {
			b.WriteString(st.Err.Render(fmt.Sprintf("  Se eliminarán: %s", strings.Join(toRemove, ", "))) + "\n")
		}
		var willList []string
		for br := range willMigrate {
			willList = append(willList, br)
		}
		if len(willList) > 0 {
			b.WriteString(st.Check.Render(fmt.Sprintf("  Se migrarán:   %s", strings.Join(willList, ", "))) + "\n")
		}
		if len(missing) > 0 {
			b.WriteString(st.Warn.Render(fmt.Sprintf("  Faltantes:     %s", strings.Join(missing, ", "))) + "\n")
		}
		b.WriteString("\n  " + st.Check.Render("[l]") + " limpiar y migrar    " + st.Err.Render("[n]") + " omitir\n")
	} else {
		var willList []string
		for br := range willMigrate {
			willList = append(willList, br)
		}
		if len(willList) > 0 {
			b.WriteString("\n" + st.Check.Render(fmt.Sprintf("  Se crearán y migrarán: %s", strings.Join(willList, ", "))) + "\n")
		}
		if len(missing) > 0 {
			b.WriteString(st.Warn.Render(fmt.Sprintf("  Faltantes: %s", strings.Join(missing, ", "))) + "\n")
		}
		b.WriteString("\n  " + st.Check.Render("[m]") + " crear y migrar    " + st.Err.Render("[n]") + " omitir\n")
	}
	b.WriteString("\n" + st.Dim.Render(fmt.Sprintf("  %d de %d", m.existingIdx+1, len(m.existingQueue))))
	return b.String()
}

func (m Model) countSelected() int {
	n := 0
	for _, r := range m.repos {
		if r.selected {
			n++
		}
	}
	return n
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
