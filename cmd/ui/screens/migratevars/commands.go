package migratevars

import (
	"fmt"

	tea "github.com/charmbracelet/bubbletea"

	"gl-migrate/internal/api"
	"gl-migrate/internal/store"
)

func (m Model) cmdLoadPreview() tea.Cmd {
	if m.originPicked == nil || m.destPicked == nil {
		return func() tea.Msg { return previewLoadedMsg{err: fmt.Errorf("repos no seleccionados")} }
	}
	originClient := m.originPicked.Client
	destClient := m.destPicked.Client
	originID := m.originPicked.Repo.ID
	destID := m.destPicked.Repo.ID
	return func() tea.Msg {
		originVars, err := originClient.ListProjectVariables(originID)
		if err != nil {
			return previewLoadedMsg{err: fmt.Errorf("error leyendo variables origen: %w", err)}
		}
		destVars, err := destClient.ListProjectVariables(destID)
		if err != nil {
			return previewLoadedMsg{err: fmt.Errorf("error leyendo variables destino: %w", err)}
		}
		destIdx := map[string]struct{}{}
		for _, dv := range destVars {
			scope := dv.EnvironmentScope
			if scope == "" {
				scope = "*"
			}
			destIdx[dv.Key+"||"+scope] = struct{}{}
		}
		var toCreate []store.CIVariable
		for _, ov := range originVars {
			scope := ov.EnvironmentScope
			if scope == "" {
				scope = "*"
			}
			if _, exists := destIdx[ov.Key+"||"+scope]; !exists {
				vType := ov.VariableType
				if vType == "" {
					vType = "env_var"
				}
				toCreate = append(toCreate, store.CIVariable{
					Key:              ov.Key,
					Value:            ov.Value,
					VariableType:     vType,
					Protected:        ov.Protected,
					Masked:           ov.Masked,
					Hidden:           ov.Hidden,
					Raw:              ov.Raw,
					EnvironmentScope: scope,
					Description:      ov.Description,
				})
			}
		}
		return previewLoadedMsg{vars: toCreate}
	}
}

func (m Model) cmdApplyMigration() tea.Cmd {
	vars := m.varsToCreate
	client := m.destPicked.Client
	destID := m.destPicked.Repo.ID
	return func() tea.Msg {
		created, failed := 0, 0
		var errs []string
		for _, v := range vars {
			err := client.CreateVariable(destID, api.CIVariable{
				Key:              v.Key,
				Value:            v.Value,
				VariableType:     v.VariableType,
				Protected:        v.Protected,
				Masked:           v.Masked,
				Hidden:           v.Hidden,
				Raw:              v.Raw,
				EnvironmentScope: v.EnvironmentScope,
				Description:      v.Description,
			})
			if err != nil {
				errs = append(errs, fmt.Sprintf("%s: %v", v.Key, err))
				failed++
			} else {
				created++
			}
		}
		return migrationDoneMsg{created: created, failed: failed, errors: errs}
	}
}
