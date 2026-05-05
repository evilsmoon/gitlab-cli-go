package migration

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"gl-migrate/internal/api"
	"gl-migrate/internal/migrator"
)

func cmdLoadGroups(client *api.Client, isOrigin bool) tea.Cmd {
	return func() tea.Msg {
		groups, err := client.ListGroups()
		return groupsLoadedMsg{groups: groups, isOrigin: isOrigin, err: err}
	}
}

func cmdLoadRepos(client *api.Client, groupID int) tea.Cmd {
	return func() tea.Msg {
		projects, err := client.ListGroupProjects(groupID)
		return reposLoadedMsg{projects: projects, err: err}
	}
}

func (m Model) cmdCheckExisting() tea.Cmd {
	repos := m.repos
	selectedDest := m.selectedDest
	originClient := m.cfg.OriginClient
	destClient := m.cfg.DestClient
	return func() tea.Msg {
		var queue []existingItem
		for _, r := range repos {
			if !r.selected || r.nameErr != nil {
				continue
			}
			oBranches, _ := originClient.ListBranches(r.project.ID)
			var obnames []string
			for _, b := range oBranches {
				obnames = append(obnames, b.Name)
			}
			item := existingItem{
				originRepo:     r.project.Path,
				destName:       r.newName,
				originBranches: obnames,
			}
			encoded := strings.ReplaceAll(selectedDest.FullPath+"/"+r.newName, "/", "%2F")
			p, err := destClient.GetProject(encoded)
			if err == nil && p.ID > 0 {
				dBranches, _ := destClient.ListBranches(p.ID)
				for _, b := range dBranches {
					item.destBranches = append(item.destBranches, b.Name)
				}
				item.exists = true
			}
			queue = append(queue, item)
		}
		return existingCheckedMsg{queue: queue}
	}
}

func (m Model) cmdBackupOriginRepos() tea.Cmd {
	originHost := m.cfg.OriginHost
	originToken := m.cfg.OriginToken
	originGroup := m.selectedOrigin.FullPath
	var toBackup []repoRow
	for _, r := range m.repos {
		if r.selected && r.nameErr == nil {
			toBackup = append(toBackup, r)
		}
	}
	return func() tea.Msg {
		stamp := time.Now().Format("20060102-150405")
		var paths []string
		for _, r := range toBackup {
			ns := strings.ReplaceAll(originGroup+"/"+r.project.Path, "/", string(os.PathSeparator))
			dir := filepath.Join("backups", filepath.Dir(ns))
			if err := os.MkdirAll(dir, 0755); err != nil {
				return backupOriginDoneMsg{err: err}
			}
			dest := filepath.Join(dir, fmt.Sprintf("%s-%s.git", r.project.Path, stamp))
			cloneURL := migrator.GitAuthURL(originHost, originToken, originGroup+"/"+r.project.Path)
			cmd := exec.Command("git", "-c", "http.sslVerify=false", "clone", "--mirror", cloneURL, dest)
			if out, err := cmd.CombinedOutput(); err != nil {
				return backupOriginDoneMsg{err: fmt.Errorf("%s: %w: %s", r.project.Path, err, out)}
			}
			paths = append(paths, dest)
		}
		return backupOriginDoneMsg{paths: paths}
	}
}

func (m Model) generateMigrationEmail() string {
	var b strings.Builder
	sep := strings.Repeat("-", 60)

	b.WriteString("Asunto: Migracion de repositorios GitLab -> accion requerida\n\n")
	b.WriteString("Estimado equipo,\n\n")
	b.WriteString("Se completo la migracion al nuevo servidor GitLab.\n")
	b.WriteString("Por favor actualicen el remote local de cada repositorio\n")
	b.WriteString("siguiendo los pasos indicados.\n\n")

	originHost := strings.TrimRight(m.cfg.OriginHost, "/")
	destHost := strings.TrimRight(m.cfg.DestHost, "/")
	originGroup := ""
	destGroup := ""
	if m.selectedOrigin != nil {
		originGroup = m.selectedOrigin.FullPath
	}
	if m.selectedDest != nil {
		destGroup = m.selectedDest.FullPath
	}

	for _, r := range m.results {
		if r.Err != nil {
			continue
		}
		b.WriteString(sep + "\n")
		b.WriteString(fmt.Sprintf("Repositorio: %s  →  %s\n", r.OriginName, r.DestName))
		b.WriteString(sep + "\n\n")

		oldURL := fmt.Sprintf("%s/%s/%s.git", originHost, originGroup, r.OriginName)
		destPath := r.DestPath
		if destPath == "" {
			destPath = strings.ToLower(r.DestName)
		}
		newURL := fmt.Sprintf("%s/%s/%s.git", destHost, destGroup, destPath)

		b.WriteString(fmt.Sprintf("  Anterior: %s\n", oldURL))
		b.WriteString(fmt.Sprintf("  Nuevo:    %s\n\n", newURL))

		b.WriteString("1. Subir cambios pendientes (si los hay):\n\n")
		b.WriteString("    git status\n")
		b.WriteString("    git add .\n")
		b.WriteString("    git commit -m \"Pendiente antes de migracion\"\n")
		b.WriteString("    git push origin <tu-rama>\n\n")

		b.WriteString("2. Actualizar el remote:\n\n")
		b.WriteString("    git remote rename origin old-origin\n")
		b.WriteString(fmt.Sprintf("    git remote add origin %s\n", newURL))
		b.WriteString("    git remote -v\n\n")

		b.WriteString("3. Configurar tracking de ramas (vinculación upstream):\n\n")
		b.WriteString("    git fetch --all\n")
		b.WriteString("    git branch -vv\n\n")

		b.WriteString("   Cada rama local necesita saber cuál es su rama remota de seguimiento.\n")
		b.WriteString("   Esto permite que 'git pull' y 'git push' funcionen sin argumentos.\n")
		b.WriteString("   Ejemplo:\n\n")
		b.WriteString("    git branch --set-upstream-to=origin/main main\n\n")

		b.WriteString("   Para configurar TODAS las ramas de una vez:\n\n")
		b.WriteString("    git for-each-ref --format='%(refname:short)' refs/heads | while read branch; do\n")
		b.WriteString("      git branch --set-upstream-to=origin/$branch $branch || true\n")
		b.WriteString("    done\n\n")

		b.WriteString("4. Validar:\n\n")
		b.WriteString("    git pull\n")
		b.WriteString("    git push\n\n")

		b.WriteString("5. Cuando todo esté estable, eliminar el remote anterior:\n\n")
		b.WriteString("    git remote remove old-origin\n\n")
	}

	b.WriteString(sep + "\n\n")
	b.WriteString("Si tienen problemas de certificado SSL ejecuten:\n\n")
	b.WriteString("    git config --global http.sslVerify false\n\n")
	b.WriteString("Saludos\n")
	return b.String()
}

func cmdCopyToClipboard(text string) tea.Cmd {
	return func() tea.Msg {
		cmd := exec.Command("cmd", "/c", "clip")
		cmd.Stdin = strings.NewReader(text)
		_ = cmd.Run()
		return emailCopiedMsg{}
	}
}

func (m Model) cmdDeleteOriginRepos() tea.Cmd {
	client := m.cfg.OriginClient
	var toDelete []api.Project
	for _, r := range m.repos {
		if r.selected && r.nameErr == nil {
			toDelete = append(toDelete, r.project)
		}
	}
	return func() tea.Msg {
		var errs []string
		deleted := 0
		for _, p := range toDelete {
			if err := client.DeleteProject(p.ID); err != nil {
				errs = append(errs, fmt.Sprintf("%s: %v", p.Path, err))
			} else {
				deleted++
			}
		}
		return deleteOriginDoneMsg{deleted: deleted, errors: errs}
	}
}

func (m Model) cmdRunMigration() tea.Cmd {
	type repoMigrate struct {
		path     string
		id       int
		destName string
	}
	var selected []repoMigrate
	for _, r := range m.repos {
		if r.selected && r.nameErr == nil {
			selected = append(selected, repoMigrate{
				path:     r.project.Path,
				id:       r.project.ID,
				destName: r.newName,
			})
		}
	}
	cfg := migrator.Config{
		OriginHost:          m.cfg.OriginHost,
		OriginToken:         m.cfg.OriginToken,
		OriginGroup:         m.selectedOrigin.FullPath,
		DestHost:            m.cfg.DestHost,
		DestToken:           m.cfg.DestToken,
		DestGroup:           m.selectedDest.FullPath,
		DestGroupID:         m.selectedDest.ID,
		RequiredBranches:    requiredBranches,
		ExtraBranches:       extraBranches,
		OriginClient:        m.cfg.OriginClient,
		DestClient:          m.cfg.DestClient,
		DoBackup:            m.optDoBackup,
		BackupDir:           "backups",
		MigrateEnvironments: m.optMigrateEnvs,
		MigrateVariables:    m.optMigrateVars,
		ProtectAfter:        m.optProtect,
		ProtectBranches:     requiredBranches,
	}
	logFn := m.cfg.LogFn
	return func() tea.Msg {
		var results []migrator.RepoResult
		for _, r := range selected {
			results = append(results, migrator.MigrateRepo(cfg, r.path, r.id, r.destName, logFn))
		}
		return migrationDoneMsg{results: results}
	}
}
