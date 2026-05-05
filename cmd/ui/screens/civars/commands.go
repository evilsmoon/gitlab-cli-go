package civars

import (
	"fmt"
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"gl-migrate/internal/api"
	"gl-migrate/internal/store"
)

func (m Model) cmdLoadGroups() tea.Cmd {
	client := m.activeClient()
	return func() tea.Msg {
		groups, err := client.ListGroups()
		return groupsLoadedMsg{groups: groups, err: err}
	}
}

func (m Model) cmdLoadRepoList() tea.Cmd {
	client := m.activeClient()
	groupID := m.selectedOrigin.ID
	return func() tea.Msg {
		projects, err := client.ListGroupProjects(groupID)
		return repoListLoadedMsg{projects: projects, err: err}
	}
}

func (m Model) cmdLoadCIVars() tea.Cmd {
	if m.cfg.DB == nil || m.selectedRepo == nil {
		return func() tea.Msg { return ciVarsLoadedMsg{} }
	}
	db := m.cfg.DB
	serverURL := m.serverURL
	repoID := m.selectedRepo.ID
	pathNS := m.selectedRepo.PathWithNamespace
	client := m.activeClient()
	return func() tea.Msg {
		vars, err := db.ListByProject(serverURL, repoID)
		if err != nil {
			return ciVarsLoadedMsg{err: err}
		}
		if len(vars) == 0 {
			apiVars, err := client.ListProjectVariables(repoID)
			if err != nil {
				return ciVarsLoadedMsg{err: err}
			}
			for _, av := range apiVars {
				vType := av.VariableType
				if vType == "" {
					vType = "env_var"
				}
				scope := av.EnvironmentScope
				if scope == "" {
					scope = "*"
				}
				sv := store.CIVariable{
					ServerURL: serverURL, ProjectID: repoID,
					ProjectPath: pathNS, Key: av.Key, Value: av.Value,
					VariableType: vType, Protected: av.Protected,
					Masked: av.Masked, Hidden: av.Hidden, Raw: av.Raw,
					EnvironmentScope: scope, Description: av.Description,
				}
				_ = db.Upsert(sv)
			}
			vars, err = db.ListByProject(serverURL, repoID)
			if err != nil {
				return ciVarsLoadedMsg{err: err}
			}
		}
		return ciVarsLoadedMsg{vars: vars}
	}
}

func (m Model) cmdSaveVar(v store.CIVariable) tea.Cmd {
	db := m.cfg.DB
	return func() tea.Msg {
		if db == nil {
			return ciVarSavedMsg{err: fmt.Errorf("DB no disponible")}
		}
		return ciVarSavedMsg{err: db.Upsert(v)}
	}
}

func (m Model) cmdDeleteVar(id int) tea.Cmd {
	db := m.cfg.DB
	return func() tea.Msg {
		if db == nil {
			return ciVarDeletedMsg{err: fmt.Errorf("DB no disponible")}
		}
		return ciVarDeletedMsg{err: db.Delete(id)}
	}
}

func (m Model) cmdLoadSyncPreview() tea.Cmd {
	if m.cfg.DB == nil || m.selectedRepo == nil {
		return func() tea.Msg { return syncPreviewMsg{err: fmt.Errorf("DB o proyecto no disponible")} }
	}
	db := m.cfg.DB
	client := m.activeClient()
	serverURL := m.serverURL
	repoID := m.selectedRepo.ID
	return func() tea.Msg {
		remoteVars, err := client.ListProjectVariables(repoID)
		if err != nil {
			return syncPreviewMsg{err: fmt.Errorf("error leyendo API: %w", err)}
		}
		remoteIdx := map[string]api.CIVariable{}
		for _, rv := range remoteVars {
			remoteIdx[rv.Key+"||"+rv.EnvironmentScope] = rv
		}
		localVars, err := db.ListByProject(serverURL, repoID)
		if err != nil {
			return syncPreviewMsg{err: err}
		}
		localIdx := map[string]store.CIVariable{}
		for _, lv := range localVars {
			localIdx[lv.Key+"||"+lv.EnvironmentScope] = lv
		}
		var creates, updates []store.CIVariable
		for k, lv := range localIdx {
			rv, exists := remoteIdx[k]
			if !exists {
				creates = append(creates, lv)
			} else if lv.Value != rv.Value || lv.Protected != rv.Protected ||
				lv.Masked != rv.Masked || lv.Raw != rv.Raw ||
				lv.VariableType != rv.VariableType || lv.Description != rv.Description {
				updates = append(updates, lv)
			}
		}
		var deletes []api.CIVariable
		for k, rv := range remoteIdx {
			if _, exists := localIdx[k]; !exists {
				deletes = append(deletes, rv)
			}
		}
		return syncPreviewMsg{creates: creates, updates: updates, deletes: deletes}
	}
}

func (m Model) cmdApplySync() tea.Cmd {
	creates := m.syncCreates
	updates := m.syncUpdates
	deletes := m.syncDeletes
	client := m.activeClient()
	repoID := m.selectedRepo.ID
	return func() tea.Msg {
		var errs []string
		created, updated, deleted := 0, 0, 0
		for _, lv := range creates {
			err := client.CreateVariable(repoID, api.CIVariable{
				Key: lv.Key, Value: lv.Value, VariableType: lv.VariableType,
				Protected: lv.Protected, Masked: lv.Masked, Hidden: lv.Hidden,
				Raw: lv.Raw, EnvironmentScope: lv.EnvironmentScope, Description: lv.Description,
			})
			if err != nil {
				errs = append(errs, fmt.Sprintf("CREATE %s: %v", lv.Key, err))
			} else {
				created++
			}
		}
		for _, lv := range updates {
			err := client.UpdateVariable(repoID, lv.Key, lv.EnvironmentScope, api.CIVariable{
				Value: lv.Value, VariableType: lv.VariableType,
				Protected: lv.Protected, Masked: lv.Masked, Hidden: lv.Hidden,
				Raw: lv.Raw, EnvironmentScope: lv.EnvironmentScope, Description: lv.Description,
			})
			if err != nil {
				errs = append(errs, fmt.Sprintf("UPDATE %s: %v", lv.Key, err))
			} else {
				updated++
			}
		}
		for _, rv := range deletes {
			err := client.DeleteVariable(repoID, rv.Key, rv.EnvironmentScope)
			if err != nil {
				errs = append(errs, fmt.Sprintf("DELETE %s: %v", rv.Key, err))
			} else {
				deleted++
			}
		}
		return syncDoneMsg{created: created, updated: updated, deleted: deleted, errors: errs}
	}
}

func (m Model) activeClient() *api.Client {
	if m.serverChoice == 1 {
		return m.cfg.DestClient
	}
	return m.cfg.OriginClient
}

func copyToClipboard(text string) {
	cmd := exec.Command("cmd", "/c", "clip")
	cmd.Stdin = strings.NewReader(text)
	_ = cmd.Run()
}
