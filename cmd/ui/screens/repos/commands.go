package repos

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"gl-migrate/internal/mailer"
	"gl-migrate/internal/migrator"
)

func (m Model) cmdLoadGroups() tea.Cmd {
	client := m.activeClient()
	db := m.cfg.DB
	serverURL := m.serverURL()
	return func() tea.Msg {
		groups, err := client.ListGroups()
		if err != nil {
			return groupsLoadedMsg{err: err}
		}
		// Persistir grupos en DB
		if db != nil {
			for _, g := range groups {
				_, _ = db.UpsertGroup(serverURL, g.ID, g.Name, g.FullPath)
			}
		}
		return groupsLoadedMsg{groups: groups}
	}
}

func (m Model) cmdLoadRepoList() tea.Cmd {
	client := m.activeClient()
	db := m.cfg.DB
	serverURL := m.serverURL()
	groupID := m.selectedOrigin.ID
	groupName := m.selectedOrigin.FullPath
	return func() tea.Msg {
		projects, err := client.ListGroupProjects(groupID)
		if err != nil {
			return repoListLoadedMsg{err: err}
		}
		// Persistir grupo y repositorios en DB
		if db != nil {
			localGroup, _ := db.UpsertGroup(serverURL, groupID, groupName, groupName)
			for _, p := range projects {
				gid := localGroup.ID
				_, _ = db.UpsertRepository(serverURL, &gid, p.ID,
					p.Name, p.Path, p.PathWithNamespace,
					p.DefaultBranch, p.Description, p.Visibility)
			}
		}
		return repoListLoadedMsg{projects: projects}
	}
}

func (m Model) cmdLoadEnvs() tea.Cmd {
	client := m.activeClient()
	db := m.cfg.DB
	serverURL := m.serverURL()
	repoGitlabID := m.selectedRepo.ID
	return func() tea.Msg {
		envs, err := client.ListEnvironments(repoGitlabID)
		if err != nil {
			return envsLoadedMsg{err: err}
		}
		// Persistir ambientes en DB
		if db != nil {
			if localRepo, err := db.GetRepository(serverURL, repoGitlabID); err == nil {
				for _, e := range envs {
					_ = db.UpsertEnvironment(localRepo.ID, e.ID, e.Name, e.State, e.ExternalURL)
				}
			}
		}
		return envsLoadedMsg{envs: envs}
	}
}

func (m Model) cmdSyncEnvironments() tea.Cmd {
	client := m.activeClient()
	db := m.cfg.DB
	serverURL := m.serverURL()
	repoGitlabID := m.selectedRepo.ID
	return func() tea.Msg {
		envs, err := client.ListEnvironments(repoGitlabID)
		if err != nil {
			return envSyncDoneMsg{err: err}
		}
		if db == nil {
			return envSyncDoneMsg{envs: envs}
		}
		localRepo, err := db.GetRepository(serverURL, repoGitlabID)
		if err != nil {
			return envSyncDoneMsg{envs: envs}
		}
		// Construir slice para SyncEnvironments
		type apiEnv = struct {
			GitlabID    int
			Name        string
			State       string
			ExternalURL string
		}
		input := make([]apiEnv, len(envs))
		for i, e := range envs {
			input[i] = apiEnv{GitlabID: e.ID, Name: e.Name, State: e.State, ExternalURL: e.ExternalURL}
		}
		res, err := db.SyncEnvironments(localRepo.ID, input)
		return envSyncDoneMsg{envs: envs, result: res, err: err}
	}
}

func (m Model) cmdCreateDefaultEnvironments() tea.Cmd {
	client := m.activeClient()
	repoID := m.selectedRepo.ID
	envNames := []string{"development", "quality", "pre-production", "main"}
	return func() tea.Msg {
		for _, name := range envNames {
			_ = client.CreateEnvironment(repoID, name, "")
		}
		envsList, err := client.ListEnvironments(repoID)
		return envsLoadedMsg{envs: envsList, err: err}
	}
}

func (m Model) cmdSaveEnv(name, externalURL string) tea.Cmd {
	client := m.activeClient()
	repoID := m.selectedRepo.ID
	envID := m.envForm.EnvID
	return func() tea.Msg {
		var err error
		if envID == 0 {
			err = client.CreateEnvironment(repoID, name, externalURL)
		} else {
			err = client.UpdateEnvironment(repoID, envID, name, externalURL)
		}
		return envSavedMsg{err: err}
	}
}

func (m Model) cmdDeleteEnv(envID int) tea.Cmd {
	client := m.activeClient()
	repoID := m.selectedRepo.ID
	return func() tea.Msg {
		return envDeletedMsg{err: client.DeleteEnvironment(repoID, envID)}
	}
}

func (m Model) cmdDeleteRepo() tea.Cmd {
	client := m.activeClient()
	repoID := m.selectedRepo.ID
	return func() tea.Msg {
		return repoDeletedMsg{err: client.DeleteProject(repoID)}
	}
}

func (m Model) repoMigrationEmail() string {
	if m.selectedRepo == nil {
		return ""
	}
	repo := m.selectedRepo
	oldURL := fmt.Sprintf("%s/%s.git", strings.TrimRight(m.cfg.OriginURL, "/"), repo.PathWithNamespace)
	newURL := fmt.Sprintf("%s/%s.git", strings.TrimRight(m.cfg.DestURL, "/"), repo.PathWithNamespace)

	sep := strings.Repeat("-", 60)
	var b strings.Builder

	b.WriteString("Asunto: Migracion de repositorio - " + repo.Path + "\n\n")
	b.WriteString("Estimado equipo,\n\n")
	b.WriteString("Se completo la migracion del siguiente repositorio al nuevo servidor.\n")
	b.WriteString("Por favor actualicen su remote local con los pasos indicados.\n\n")
	b.WriteString(sep + "\n")
	b.WriteString(fmt.Sprintf("  %s\n", repo.PathWithNamespace))
	b.WriteString(sep + "\n\n")
	b.WriteString(fmt.Sprintf("  Anterior: %s\n", oldURL))
	// b.WriteString(fmt.Sprintf("  Nuevo:    %s\n\n", newURL))

	b.WriteString("1. Subir cambios pendientes (si los hay):\n\n")
	b.WriteString("    git status\n")
	b.WriteString("    git add .\n")
	b.WriteString("    git commit -m \"Pendiente antes de migracion\"\n")
	b.WriteString("    git push origin <tu-rama>\n\n")

	b.WriteString("2. Actualizar el remote:\n\n")
	b.WriteString("    git remote rename origin old-origin\n")
	b.WriteString(fmt.Sprintf("    git remote add origin %s\n", newURL))
	b.WriteString("    git remote -v\n\n")

	b.WriteString("3. Sincronizar y actualizar tracking de ramas:\n\n")
	b.WriteString("    git fetch --all\n")
	b.WriteString("    git branch -vv\n")
	for _, br := range []string{"main", "quality", "pre-production", "development"} {
		b.WriteString(fmt.Sprintf("    git branch --set-upstream-to=origin/%s %s\n", br, br))
	}
	b.WriteString("\n")

	b.WriteString("4. Validar:\n\n")
	b.WriteString("    git pull\n")
	b.WriteString("    git push\n\n")

	b.WriteString("5. Cuando todo este estable, eliminar el remote anterior:\n\n")
	b.WriteString("    git remote remove old-origin\n\n")

	b.WriteString(sep + "\n\n")
	b.WriteString("Si tienen problemas de certificado SSL ejecutar una sola vez:\n\n")
	b.WriteString("    git config --global http.sslVerify false\n\n")
	b.WriteString("Saludos\n")
	return b.String()
}

func (m Model) cmdCopyRepoGuideEmail() tea.Cmd {
	text := m.repoMigrationEmail()
	return func() tea.Msg {
		cmd := exec.Command("cmd", "/c", "clip")
		cmd.Stdin = strings.NewReader(text)
		_ = cmd.Run()
		return guideEmailCopiedMsg{}
	}
}

// repoNewURLEmail genera el correo para informar al equipo sobre la nueva URL
// del repositorio en el servidor actual (sin comparar origen→destino).
func (m Model) repoNewURLEmail() string {
	if m.selectedRepo == nil {
		return ""
	}
	repo := m.selectedRepo
	newURL := fmt.Sprintf("%s/%s.git", strings.TrimRight(m.serverURL(), "/"), repo.PathWithNamespace)
	sep := strings.Repeat("-", 60)

	var b strings.Builder
	b.WriteString(fmt.Sprintf("Estimado equipo,\n\n"))
	b.WriteString("El repositorio indicado está disponible en el nuevo servidor.\n")
	b.WriteString("Por favor actualicen su remote local con los pasos a continuación.\n\n")
	b.WriteString(sep + "\n")
	b.WriteString(fmt.Sprintf("  %s\n", repo.PathWithNamespace))
	b.WriteString(sep + "\n\n")
	b.WriteString(fmt.Sprintf("  Nueva URL: %s\n\n", newURL))

	b.WriteString("1. Subir cambios pendientes (si los hay):\n\n")
	b.WriteString("    git status\n")
	b.WriteString("    git add .\n")
	b.WriteString("    git commit -m \"Pendiente\"\n")
	b.WriteString("    git push origin <tu-rama>\n\n")

	b.WriteString("2. Actualizar el remote:\n\n")
	b.WriteString("    git remote rename origin old-origin\n")
	b.WriteString(fmt.Sprintf("    git remote add origin %s\n", newURL))
	b.WriteString("    git remote -v\n\n")

	b.WriteString("3. Sincronizar y actualizar tracking de ramas:\n\n")
	b.WriteString("    git fetch --all\n")
	b.WriteString("    git branch -vv\n")
	for _, br := range []string{"main", "quality", "pre-production", "development"} {
		b.WriteString(fmt.Sprintf("    git branch --set-upstream-to=origin/%s %s\n", br, br))
	}
	b.WriteString("\n")

	b.WriteString("4. Validar:\n\n")
	b.WriteString("    git pull\n")
	b.WriteString("    git push\n\n")

	b.WriteString("5. Cuando todo esté estable, eliminar el remote anterior:\n\n")
	b.WriteString("    git remote remove old-origin\n\n")

	b.WriteString(sep + "\n\n")
	b.WriteString("Si tienen problemas de certificado SSL ejecutar una sola vez:\n\n")
	b.WriteString("    git config --global http.sslVerify false\n\n")
	b.WriteString("Saludos\n")
	return b.String()
}

func (m Model) cmdSendEmail() tea.Cmd {
	cfg := m.cfg.SMTP
	to := append([]string{}, m.emailTo...)
	cc := append([]string{}, m.emailCC...)
	subject := m.emailSubject
	body := m.emailEditor.Value()
	return func() tea.Msg {
		err := mailer.Send(cfg, to, cc, subject, body)
		return emailSentMsg{err: err}
	}
}

func (m Model) cmdBackupRepo() tea.Cmd {
	repo := m.selectedRepo
	serverURL := m.serverURL()
	token := m.activeClient().Token
	return func() tea.Msg {
		// backups/<group>/<repo>-20060102-150405.git
		ns := strings.ReplaceAll(repo.PathWithNamespace, "/", string(os.PathSeparator))
		dir := filepath.Join("backups", filepath.Dir(ns))
		if err := os.MkdirAll(dir, 0755); err != nil {
			return repoBackedUpMsg{err: err}
		}
		stamp := time.Now().Format("20060102-150405")
		dest := filepath.Join(dir, fmt.Sprintf("%s-%s.git", repo.Path, stamp))
		cloneURL := migrator.GitAuthURL(serverURL, token, repo.PathWithNamespace)
		cmd := exec.Command("git", "-c", "http.sslVerify=false", "clone", "--mirror", cloneURL, dest)
		if out, err := cmd.CombinedOutput(); err != nil {
			return repoBackedUpMsg{err: fmt.Errorf("%w: %s", err, out)}
		}
		return repoBackedUpMsg{path: dest}
	}
}

// cmdSyncRepoList sincroniza la lista de repos del grupo con la DB y marca los eliminados.
func (m Model) cmdSyncRepoList() tea.Cmd {
	client := m.activeClient()
	db := m.cfg.DB
	serverURL := m.serverURL()
	groupGitlabID := m.selectedOrigin.ID
	groupName := m.selectedOrigin.FullPath
	return func() tea.Msg {
		projects, err := client.ListGroupProjects(groupGitlabID)
		if err != nil {
			return repoListLoadedMsg{err: err}
		}
		if db != nil {
			localGroup, _ := db.UpsertGroup(serverURL, groupGitlabID, groupName, groupName)
			type repoIn = struct {
				GitlabID          int
				Name              string
				Path              string
				PathWithNamespace string
				DefaultBranch     string
				Description       string
				Visibility        string
			}
			input := make([]repoIn, len(projects))
			for i, p := range projects {
				input[i] = repoIn{
					GitlabID: p.ID, Name: p.Name, Path: p.Path,
					PathWithNamespace: p.PathWithNamespace, DefaultBranch: p.DefaultBranch,
					Description: p.Description, Visibility: p.Visibility,
				}
			}
			gid := localGroup.ID
			_, _ = db.SyncRepositories(serverURL, &gid, input)
		}
		return repoListLoadedMsg{projects: projects}
	}
}
