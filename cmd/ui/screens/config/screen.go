// Package config implementa la pantalla de configuración con dos pestañas:
// "GitLab" (origin + dest) y "SMTP" (correo saliente).
package config

import (
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	st "gl-migrate/cmd/ui/atoms/styles"
	"gl-migrate/internal/mailer"
)

// DoneMsg es enviado al padre cuando el usuario confirma la configuración.
type DoneMsg struct {
	Action      int
	OriginURL   string
	OriginToken string
	DestURL     string
	DestToken   string
	SMTP        mailer.Config
}

// BackMsg es enviado al padre cuando el usuario presiona ESC en la primera pestaña.
type BackMsg struct{}

// Defaults agrupa los valores por defecto para todos los campos.
type Defaults struct {
	GitLab [4]string     // OriginURL, OriginToken, DestURL, DestToken
	SMTP   mailer.Config
}

type tab int

const (
	tabGitLab tab = iota
	tabSMTP
	tabCount
)

// Model es el estado de la pantalla de configuración.
type Model struct {
	activeTab  tab
	gitInputs  []textinput.Model // 4 campos GitLab
	smtpInputs []textinput.Model // 6 campos SMTP
	focusIdx   int               // índice dentro de la pestaña activa
	action     int
}

var gitLabLabels = []string{
	"URL servidor origen", "Token origen",
	"URL servidor destino", "Token destino",
}
var gitLabPlaceholders = []string{
	"https://gitlab.example.com", "glpat-...",
	"https://gitlab.dest.com", "glpat-...",
}

var smtpLabels = []string{
	"Host SMTP", "Puerto", "Usuario", "Contraseña",
	"Remitente (From)", "Destinatarios principales (separar con ;)",
}
var smtpPlaceholders = []string{
	"smtp.gmail.com", "587",
	"usuario@empresa.com", "",
	"usuario@empresa.com", "dev1@empresa.com;dev2@empresa.com",
}

// New crea la pantalla de configuración con valores por defecto.
func New(action int, d Defaults) Model {
	gitVals := [4]string{d.GitLab[0], d.GitLab[1], d.GitLab[2], d.GitLab[3]}
	smtpVals := [6]string{
		d.SMTP.Host, d.SMTP.Port, d.SMTP.User, d.SMTP.Pass,
		d.SMTP.From, strings.Join(d.SMTP.Primary, ";"),
	}

	gitInputs := make([]textinput.Model, 4)
	for i := range gitInputs {
		t := textinput.New()
		t.Placeholder = gitLabPlaceholders[i]
		t.CharLimit = 512
		if i == 1 || i == 3 { // tokens
			t.EchoMode = textinput.EchoPassword
			t.EchoCharacter = '•'
		}
		t.SetValue(gitVals[i])
		gitInputs[i] = t
	}
	gitInputs[0].Focus()

	smtpInputs := make([]textinput.Model, 6)
	for i := range smtpInputs {
		t := textinput.New()
		t.Placeholder = smtpPlaceholders[i]
		t.CharLimit = 512
		if i == 3 { // contraseña SMTP
			t.EchoMode = textinput.EchoPassword
			t.EchoCharacter = '•'
		}
		t.SetValue(smtpVals[i])
		smtpInputs[i] = t
	}

	return Model{
		activeTab:  tabGitLab,
		gitInputs:  gitInputs,
		smtpInputs: smtpInputs,
		focusIdx:   0,
		action:     action,
	}
}

// NewLegacy es un constructor compatible con la firma anterior [4]string.
func NewLegacy(action int, defaults [4]string) Model {
	return New(action, Defaults{GitLab: defaults})
}

func (m Model) Init() tea.Cmd { return textinput.Blink }

func (m Model) activeInputs() []textinput.Model {
	if m.activeTab == tabGitLab {
		return m.gitInputs
	}
	return m.smtpInputs
}

func (m *Model) setActiveInputs(inputs []textinput.Model) {
	if m.activeTab == tabGitLab {
		m.gitInputs = inputs
	} else {
		m.smtpInputs = inputs
	}
}

func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		inputs := m.activeInputs()
		var cmd tea.Cmd
		inputs[m.focusIdx], cmd = inputs[m.focusIdx].Update(msg)
		m.setActiveInputs(inputs)
		return m, cmd
	}

	inputs := m.activeInputs()
	maxIdx := len(inputs) - 1

	switch key.String() {
	case "tab", "down":
		inputs[m.focusIdx].Blur()
		m.focusIdx = (m.focusIdx + 1) % len(inputs)
		inputs[m.focusIdx].Focus()
		m.setActiveInputs(inputs)
		return m, textinput.Blink

	case "shift+tab", "up":
		inputs[m.focusIdx].Blur()
		m.focusIdx = (m.focusIdx - 1 + len(inputs)) % len(inputs)
		inputs[m.focusIdx].Focus()
		m.setActiveInputs(inputs)
		return m, textinput.Blink

	case "ctrl+right", "ctrl+l":
		return m.switchTab((int(m.activeTab) + 1) % int(tabCount))

	case "ctrl+left", "ctrl+h":
		return m.switchTab((int(m.activeTab) - 1 + int(tabCount)) % int(tabCount))

	case "esc":
		if m.activeTab == tabSMTP {
			return m.switchTab(int(tabGitLab))
		}
		return m, emit(BackMsg{})

	case "enter":
		if m.focusIdx < maxIdx {
			inputs[m.focusIdx].Blur()
			m.focusIdx++
			inputs[m.focusIdx].Focus()
			m.setActiveInputs(inputs)
			return m, textinput.Blink
		}
		// Último campo de la pestaña activa
		if m.activeTab == tabGitLab {
			// Validar los 4 campos GitLab antes de continuar
			for i := 0; i < 4; i++ {
				if strings.TrimSpace(m.gitInputs[i].Value()) == "" {
					return m, nil
				}
			}
			// Ir a pestaña SMTP
			return m.switchTab(int(tabSMTP))
		}
		// En pestaña SMTP: confirmar todo
		return m, emit(m.buildDone())
	}

	var cmd tea.Cmd
	inputs[m.focusIdx], cmd = inputs[m.focusIdx].Update(msg)
	m.setActiveInputs(inputs)
	return m, cmd
}

func (m Model) switchTab(idx int) (Model, tea.Cmd) {
	inputs := m.activeInputs()
	inputs[m.focusIdx].Blur()
	m.setActiveInputs(inputs)

	m.activeTab = tab(idx)
	m.focusIdx = 0
	newInputs := m.activeInputs()
	newInputs[0].Focus()
	m.setActiveInputs(newInputs)
	return m, textinput.Blink
}

func (m Model) buildDone() DoneMsg {
	primary := parsePrimary(m.smtpInputs[5].Value())
	return DoneMsg{
		Action:      m.action,
		OriginURL:   m.gitInputs[0].Value(),
		OriginToken: m.gitInputs[1].Value(),
		DestURL:     m.gitInputs[2].Value(),
		DestToken:   m.gitInputs[3].Value(),
		SMTP: mailer.Config{
			Host:    strings.TrimSpace(m.smtpInputs[0].Value()),
			Port:    strings.TrimSpace(m.smtpInputs[1].Value()),
			User:    strings.TrimSpace(m.smtpInputs[2].Value()),
			Pass:    m.smtpInputs[3].Value(),
			From:    strings.TrimSpace(m.smtpInputs[4].Value()),
			Primary: primary,
		},
	}
}

func parsePrimary(raw string) []string {
	var out []string
	for _, p := range strings.Split(raw, ";") {
		if e := strings.TrimSpace(p); e != "" {
			out = append(out, e)
		}
	}
	return out
}

func (m Model) View() string {
	var b strings.Builder

	// ── Pestañas ──────────────────────────────────────────────────────────────
	tabs := []string{"  GitLab  ", "  SMTP  "}
	var tabBar strings.Builder
	for i, t := range tabs {
		if tab(i) == m.activeTab {
			tabBar.WriteString(st.Selected.Render("▶" + t))
		} else {
			tabBar.WriteString(st.Dim.Render("  " + t))
		}
		if i < len(tabs)-1 {
			tabBar.WriteString(st.Dim.Render(" │ "))
		}
	}
	b.WriteString(tabBar.String() + "\n")
	b.WriteString(st.Dim.Render(strings.Repeat("─", 60)) + "\n\n")

	// ── Contenido de la pestaña activa ────────────────────────────────────────
	switch m.activeTab {
	case tabGitLab:
		b.WriteString(st.Subtitle.Render("  Servidor origen") + "\n\n")
		for i := 0; i < 2; i++ {
			b.WriteString(renderField(gitLabLabels[i], m.gitInputs[i], m.focusIdx == i))
		}
		b.WriteString("\n" + st.Subtitle.Render("  Servidor destino") + "\n\n")
		for i := 2; i < 4; i++ {
			b.WriteString(renderField(gitLabLabels[i], m.gitInputs[i], m.focusIdx == i))
		}
		b.WriteString(st.Dim.Render("  Tab/↑↓ navegar    Enter / Ctrl+→ ir a SMTP    Esc menú"))

	case tabSMTP:
		b.WriteString(st.Subtitle.Render("  Configuración de correo SMTP") +
			"  " + st.Dim.Render("(opcional)") + "\n\n")
		for i, inp := range m.smtpInputs {
			b.WriteString(renderField(smtpLabels[i], inp, m.focusIdx == i))
		}
		b.WriteString(st.Dim.Render("  Tab/↑↓ navegar    Enter confirmar    Esc ← GitLab"))
	}

	return b.String()
}

func renderField(label string, inp textinput.Model, focused bool) string {
	cur := "  "
	if focused {
		cur = st.Selected.Render("▶ ")
	}
	return cur + st.Dim.Render(label) + "\n" +
		"  " + inp.View() + "\n\n"
}

func emit(msg tea.Msg) tea.Cmd { return func() tea.Msg { return msg } }
