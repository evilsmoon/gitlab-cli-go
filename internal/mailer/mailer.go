// Package mailer envía correos vía SMTP.
// Soporta STARTTLS (puerto 587) y TLS directo (puerto 465).
package mailer

import (
	"crypto/tls"
	"fmt"
	"net/smtp"
	"strings"
)

// Config contiene la configuración SMTP y los destinatarios principales.
type Config struct {
	Host    string
	Port    string
	User    string
	Pass    string
	From    string
	Primary []string // destinatarios principales del .env
}

// Enabled informa si la configuración SMTP está completa y lista para usar.
func (c Config) Enabled() bool {
	return c.Host != "" && c.Port != "" && c.User != "" && c.Pass != "" && c.From != ""
}

// Send envía un correo plain-text. cc puede estar vacío.
func Send(cfg Config, to, cc []string, subject, body string) error {
	if len(to) == 0 {
		return fmt.Errorf("no hay destinatarios")
	}

	var hdr strings.Builder
	hdr.WriteString(fmt.Sprintf("From: %s\r\n", cfg.From))
	hdr.WriteString(fmt.Sprintf("To: %s\r\n", strings.Join(to, ", ")))
	if len(cc) > 0 {
		hdr.WriteString(fmt.Sprintf("Cc: %s\r\n", strings.Join(cc, ", ")))
	}
	hdr.WriteString(fmt.Sprintf("Subject: %s\r\n", subject))
	hdr.WriteString("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n")

	msg := []byte(hdr.String() + body)
	auth := smtp.PlainAuth("", cfg.User, cfg.Pass, cfg.Host)
	addr := cfg.Host + ":" + cfg.Port

	// Los destinatarios reales del sobre SMTP incluyen CC
	allRcpt := append(append([]string{}, to...), cc...)

	if cfg.Port == "465" {
		return sendTLS(addr, cfg.Host, auth, cfg.From, allRcpt, msg)
	}
	return smtp.SendMail(addr, auth, cfg.From, allRcpt, msg)
}

func sendTLS(addr, host string, auth smtp.Auth, from string, to []string, msg []byte) error {
	conn, err := tls.Dial("tcp", addr, &tls.Config{ServerName: host})
	if err != nil {
		return err
	}
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		return err
	}
	defer c.Quit()
	if err = c.Auth(auth); err != nil {
		return err
	}
	if err = c.Mail(from); err != nil {
		return err
	}
	for _, r := range to {
		if err = c.Rcpt(strings.TrimSpace(r)); err != nil {
			return err
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err = w.Write(msg); err != nil {
		return err
	}
	return w.Close()
}
