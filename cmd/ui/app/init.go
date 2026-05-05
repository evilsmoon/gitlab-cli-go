package app

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	zone "github.com/lrstanley/bubblezone"

	"gl-migrate/cmd/ui/screens/config"
	"gl-migrate/cmd/ui/screens/menu"
	"gl-migrate/cmd/ui/screens/migration"
	"gl-migrate/internal/api"
	"gl-migrate/internal/crypto"
	"gl-migrate/internal/mailer"
	"gl-migrate/internal/store"
)

// New crea el modelo raíz de la aplicación cargando configuración del .env.
func New() Model {
	zone.NewGlobal()

	env := loadEnv(".env")
	secret := envOr(env, "JWT_SECRET_KEY", envOr(env, "SECRET_KEY", ""))

	originURL := envOr(env, "ORIGIN_URL", "")
	originToken := crypto.MaybeDecrypt(env["ORIGIN_TOKEN"], secret)
	destURL := envOr(env, "DEST_URL", "")
	destToken := crypto.MaybeDecrypt(env["DEST_TOKEN"], secret)

	smtpCfg := mailer.Config{
		Host:    envOr(env, "SMTP_HOST", ""),
		Port:    envOr(env, "SMTP_PORT", "587"),
		User:    envOr(env, "SMTP_USER", ""),
		Pass:    crypto.MaybeDecrypt(env["SMTP_PASS"], secret),
		From:    envOr(env, "SMTP_FROM", ""),
		Primary: parseSemicolon(env["EMAIL_PRIMARY"]),
	}

	db, _ := store.Open("gl-migrate.db")

	sp := spinner.New()
	sp.Spinner = spinner.Dot
	sp.Style = lipgloss.NewStyle().Foreground(lipgloss.Color("#7E9CD8"))

	m := Model{
		originURL:      originURL,
		originToken:    originToken,
		destURL:        destURL,
		destToken:      destToken,
		smtpCfg:        smtpCfg,
		db:             db,
		spinner:        sp,
		sep:            strings.Repeat("─", 60),
		menuModel:      menu.New(),
		configDefaults: [4]string{originURL, originToken, destURL, destToken},
	}

	if m.hasCredentials() {
		m.screen = ScreenMenu
	} else {
		m.screen = ScreenConfig
		m.pendingAction = -1
		m.configModel = config.New(-1, config.Defaults{
			GitLab: m.configDefaults,
			SMTP:   smtpCfg,
		})
	}

	return m
}

// hasCredentials devuelve true si las cuatro credenciales GitLab están cargadas.
func (m Model) hasCredentials() bool {
	return m.originURL != "" && m.originToken != "" &&
		m.destURL != "" && m.destToken != ""
}

// SetProgram almacena el *tea.Program para que los callbacks puedan enviar mensajes.
func (m *Model) SetProgram(p *tea.Program) {
	m.prog = p
}

func (m *Model) makeLogFn() func(string) {
	prog := m.prog
	return func(line string) {
		if prog != nil {
			prog.Send(migration.LogMsg(line))
		}
	}
}

func (m *Model) buildClients() (*api.Client, *api.Client) {
	origin := api.NewClient(m.originURL, m.originToken)
	dest := api.NewClient(m.destURL, m.destToken)
	return origin, dest
}

// saveEnv persiste todas las credenciales en el .env, cifrando los valores
// sensibles si JWT_SECRET_KEY está definida.
func saveEnv(path string, gitLab [4]string, smtp mailer.Config) {
	env := loadEnv(path)
	secret := envOr(env, "JWT_SECRET_KEY", envOr(env, "SECRET_KEY", ""))

	var b strings.Builder
	b.WriteString(fmt.Sprintf("ORIGIN_URL=%s\n", gitLab[0]))
	b.WriteString(fmt.Sprintf("ORIGIN_TOKEN=%s\n", crypto.MaybeEncrypt(gitLab[1], secret)))
	b.WriteString(fmt.Sprintf("DEST_URL=%s\n", gitLab[2]))
	b.WriteString(fmt.Sprintf("DEST_TOKEN=%s\n", crypto.MaybeEncrypt(gitLab[3], secret)))
	if secret != "" {
		b.WriteString(fmt.Sprintf("JWT_SECRET_KEY=%s\n", secret))
	}
	if smtp.Host != "" {
		b.WriteString(fmt.Sprintf("SMTP_HOST=%s\n", smtp.Host))
		b.WriteString(fmt.Sprintf("SMTP_PORT=%s\n", smtp.Port))
		b.WriteString(fmt.Sprintf("SMTP_USER=%s\n", smtp.User))
		b.WriteString(fmt.Sprintf("SMTP_PASS=%s\n", crypto.MaybeEncrypt(smtp.Pass, secret)))
		b.WriteString(fmt.Sprintf("SMTP_FROM=%s\n", smtp.From))
		b.WriteString(fmt.Sprintf("EMAIL_PRIMARY=%s\n", strings.Join(smtp.Primary, ";")))
	}
	_ = os.WriteFile(path, []byte(b.String()), 0600)
}

// ── helpers ──────────────────────────────────────────────────────────────────

func parseSemicolon(raw string) []string {
	var out []string
	for _, p := range strings.Split(raw, ";") {
		if e := strings.TrimSpace(p); e != "" {
			out = append(out, e)
		}
	}
	return out
}

func loadEnv(path string) map[string]string {
	env := map[string]string{}
	f, err := os.Open(path)
	if err != nil {
		return env
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if k != "" {
			env[k] = v
		}
	}
	return env
}

func envOr(env map[string]string, key, fallback string) string {
	if v, ok := env[key]; ok && v != "" {
		return v
	}
	return fallback
}
