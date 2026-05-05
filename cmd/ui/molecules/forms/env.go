package forms

import (
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

// EnvForm maneja el estado del formulario de ambientes GitLab.
type EnvForm struct {
	Name        textinput.Model
	ExternalURL textinput.Model
	Focus       int
	EnvID       int // 0 = nuevo ambiente
}

func NewEnvForm() EnvForm {
	mk := func(ph string) textinput.Model {
		t := textinput.New()
		t.Placeholder = ph
		t.CharLimit = 512
		return t
	}
	f := EnvForm{
		Name:        mk("nombre del ambiente"),
		ExternalURL: mk("https://..."),
	}
	f.Name.Focus()
	return f
}

func (f *EnvForm) FocusField(idx int) {
	f.Name.Blur()
	f.ExternalURL.Blur()
	f.Focus = idx
	switch idx {
	case 0:
		f.Name.Focus()
	case 1:
		f.ExternalURL.Focus()
	}
}

func (f EnvForm) Update(msg tea.Msg) (EnvForm, tea.Cmd) {
	var cmd tea.Cmd
	switch f.Focus {
	case 0:
		f.Name, cmd = f.Name.Update(msg)
	case 1:
		f.ExternalURL, cmd = f.ExternalURL.Update(msg)
	}
	return f, cmd
}
