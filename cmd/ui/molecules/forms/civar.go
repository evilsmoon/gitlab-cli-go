// Package forms contiene los formularios reutilizables de la TUI.
package forms

import (
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

// CIFormFields es el número de campos del formulario de variables CI/CD.
const CIFormFields = 7

// CIVarForm maneja el estado del formulario de variables CI/CD.
type CIVarForm struct {
	Key         textinput.Model
	Value       textinput.Model
	EnvScope    textinput.Model
	Description textinput.Model
	Visibility  int  // 0=Visible  1=Masked  2=Masked+Hidden
	Protected   bool
	ExpandRef   bool
	Focus       int
	EditingID   int // 0 = nueva variable
}

func NewCIVarForm() CIVarForm {
	mk := func(ph string) textinput.Model {
		t := textinput.New()
		t.Placeholder = ph
		t.CharLimit = 512
		return t
	}
	f := CIVarForm{
		Key:         mk("KEY"),
		Value:       mk("valor"),
		EnvScope:    mk("* (todos los ambientes)"),
		Description: mk("descripción opcional"),
		ExpandRef:   true,
	}
	f.Key.Focus()
	return f
}

func (f *CIVarForm) FocusField(idx int) {
	f.Key.Blur()
	f.Value.Blur()
	f.EnvScope.Blur()
	f.Description.Blur()
	f.Focus = idx
	switch idx {
	case 0:
		f.Key.Focus()
	case 1:
		f.Value.Focus()
	case 2:
		f.EnvScope.Focus()
	case 6:
		f.Description.Focus()
	}
}

// Update propaga el mensaje al campo activo y devuelve el form actualizado.
func (f CIVarForm) Update(msg tea.Msg) (CIVarForm, tea.Cmd) {
	var cmd tea.Cmd
	switch f.Focus {
	case 0:
		f.Key, cmd = f.Key.Update(msg)
	case 1:
		f.Value, cmd = f.Value.Update(msg)
	case 2:
		f.EnvScope, cmd = f.EnvScope.Update(msg)
	case 6:
		f.Description, cmd = f.Description.Update(msg)
	}
	return f, cmd
}
