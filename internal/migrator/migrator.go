package migrator

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"gl-migrate/internal/api"
)

// Config agrupa toda la configuración necesaria para una migración.
type Config struct {
	OriginHost       string
	OriginToken      string
	OriginGroup      string
	DestHost         string
	DestToken        string
	DestGroup        string
	DestGroupID      int
	RequiredBranches []string
	ExtraBranches    []string

	// Clientes API para operaciones que usan la API de GitLab.
	OriginClient *api.Client
	DestClient   *api.Client

	// Opciones del nuevo flujo.
	DoBackup            bool
	BackupDir           string
	MigrateEnvironments bool
	MigrateVariables    bool
	ProtectAfter        bool
	ProtectBranches     []string
}

// RepoResult contiene el resultado de migrar un repositorio.
type RepoResult struct {
	OriginName      string
	DestName        string // TitleCase, usado como display name en GitLab
	DestPath        string // lowercase, usado en la URL del proyecto
	Migrated        bool
	MissingBranches []string
	BackupPath      string
	EnvsCreated     int
	VarsCreated     int
	BranchesLocked  []string
	Err             error
}

// NewRepoName aplica las reglas de transformación de nombre.
//
//	mf-portal              → FrontPortal
//	ms-auth                → BackAuth
//	ms-accounting-ledger   → BackAccountingLedger
//	lib-database           → LibDatabase
func NewRepoName(repo string) (string, error) {
	switch {
	case strings.HasPrefix(repo, "mf-"):
		return "Front" + toCamel(strings.TrimPrefix(repo, "mf-")), nil
	case strings.HasPrefix(repo, "ms-accounting-"):
		return "BackAccounting" + toCamel(strings.TrimPrefix(repo, "ms-accounting-")), nil
	case strings.HasPrefix(repo, "ms-"):
		return "Back" + toCamel(strings.TrimPrefix(repo, "ms-")), nil
	case strings.HasPrefix(repo, "lib-"):
		return "Lib" + toCamel(strings.TrimPrefix(repo, "lib-")), nil
	default:
		return "", fmt.Errorf("patrón no reconocido: %s", repo)
	}
}

// toCamel convierte "my-name" → "MyName".
func toCamel(s string) string {
	parts := strings.Split(s, "-")
	var out strings.Builder
	for _, p := range parts {
		if len(p) == 0 {
			continue
		}
		out.WriteString(strings.ToUpper(p[:1]) + p[1:])
	}
	return out.String()
}

// CamelizeName sugiere un nombre destino para repos cuyo patrón no es
// reconocido por NewRepoName. Separa por -, _ o espacio y capitaliza cada
// parte. Se usa como semilla cuando el usuario edita el nombre manualmente.
func CamelizeName(s string) string {
	parts := strings.FieldsFunc(s, func(r rune) bool {
		return r == '-' || r == '_' || r == ' '
	})
	var out strings.Builder
	for _, p := range parts {
		if len(p) == 0 {
			continue
		}
		out.WriteString(strings.ToUpper(p[:1]) + p[1:])
	}
	return out.String()
}

// encodePath reemplaza / por %2F para URLs de API.
func encodePath(s string) string {
	return strings.ReplaceAll(s, "/", "%2F")
}

// GitAuthURL construye la URL con oauth2 token embebido para git clone/push.
func GitAuthURL(host, token, path string) string {
	host = strings.TrimPrefix(host, "https://")
	host = strings.TrimPrefix(host, "http://")
	return fmt.Sprintf("https://oauth2:%s@%s/%s.git", token, host, path)
}

// getRemoteBranches consulta las ramas del repo remoto via git ls-remote.
func getRemoteBranches(originURL string) ([]string, error) {
	cmd := exec.Command("git", "-c", "http.sslVerify=false", "ls-remote", "--heads", originURL)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git ls-remote: %w", err)
	}
	var branches []string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) < 2 {
			continue
		}
		if ref := parts[1]; strings.HasPrefix(ref, "refs/heads/") {
			branches = append(branches, strings.TrimPrefix(ref, "refs/heads/"))
		}
	}
	return branches, nil
}

// projectExists verifica si el proyecto ya existe en el destino.
// Devuelve el ID del proyecto o 0 si no existe.
func projectExists(host, token, groupPath, repoName string) (int, bool) {
	encoded := encodePath(groupPath + "/" + repoName)
	u := fmt.Sprintf("%s/api/v4/projects/%s", host, encoded)
	req, _ := http.NewRequest("GET", u, nil)
	req.Header.Set("PRIVATE-TOKEN", token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		return 0, false
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var p struct {
		ID int `json:"id"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return 0, false
	}
	return p.ID, p.ID > 0
}

// createProject crea un proyecto nuevo en el grupo destino.
// `name` queda como display name (ej: BackAuth) y `path` define la URL del
// proyecto (ej: backauth). Mandar `path` explícito evita que GitLab decida
// solo y nos asegura coincidencia con la URL usada en el push.
func createProject(host, token, name, path string, namespaceID int) error {
	u := fmt.Sprintf("%s/api/v4/projects", host)
	params := url.Values{
		"name":         {name},
		"path":         {path},
		"namespace_id": {fmt.Sprintf("%d", namespaceID)},
		"visibility":   {"private"},
	}
	req, _ := http.NewRequest("POST", u, strings.NewReader(params.Encode()))
	req.Header.Set("PRIVATE-TOKEN", token)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(body))
	}
	return nil
}

// unprotectAllBranches elimina todas las protecciones de ramas del proyecto
// para permitir force push durante la migración.
func unprotectAllBranches(host, token string, projectID int, logFn func(string)) {
	u := fmt.Sprintf("%s/api/v4/projects/%d/protected_branches?per_page=100", host, projectID)
	req, _ := http.NewRequest("GET", u, nil)
	req.Header.Set("PRIVATE-TOKEN", token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var branches []struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(body, &branches) != nil || len(branches) == 0 {
		return
	}
	for _, b := range branches {
		du := fmt.Sprintf("%s/api/v4/projects/%d/protected_branches/%s",
			host, projectID, url.PathEscape(b.Name))
		dreq, _ := http.NewRequest("DELETE", du, nil)
		dreq.Header.Set("PRIVATE-TOKEN", token)
		if dresp, err := http.DefaultClient.Do(dreq); err == nil {
			dresp.Body.Close()
			logFn(fmt.Sprintf("   🔓 Desprotegida: %s", b.Name))
		}
	}
}

// deleteBranch elimina una rama del proyecto destino vía API.
func deleteBranch(host, token string, projectID int, branch string) error {
	encoded := url.PathEscape(branch)
	u := fmt.Sprintf("%s/api/v4/projects/%d/repository/branches/%s", host, projectID, encoded)
	req, _ := http.NewRequest("DELETE", u, nil)
	req.Header.Set("PRIVATE-TOKEN", token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return nil
}

// tempDefaultBranch es el nombre de la rama temporal que usamos como default
// para poder borrar/sobrescribir la default real durante una re-migración.
const tempDefaultBranch = "__gl_migrate_tmp__"

// getDefaultBranch devuelve el default_branch actual del proyecto.
func getDefaultBranch(host, token string, projectID int) (string, error) {
	u := fmt.Sprintf("%s/api/v4/projects/%d", host, projectID)
	req, _ := http.NewRequest("GET", u, nil)
	req.Header.Set("PRIVATE-TOKEN", token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var p struct {
		DefaultBranch string `json:"default_branch"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return "", err
	}
	return p.DefaultBranch, nil
}

// createBranch crea una rama nueva apuntando al ref dado (otra rama o SHA).
func createBranch(host, token string, projectID int, branch, ref string) error {
	u := fmt.Sprintf("%s/api/v4/projects/%d/repository/branches", host, projectID)
	params := url.Values{
		"branch": {branch},
		"ref":    {ref},
	}
	req, _ := http.NewRequest("POST", u, strings.NewReader(params.Encode()))
	req.Header.Set("PRIVATE-TOKEN", token)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(body))
	}
	return nil
}

// setDefaultBranch cambia el default_branch del proyecto.
func setDefaultBranch(host, token string, projectID int, branch string) error {
	u := fmt.Sprintf("%s/api/v4/projects/%d", host, projectID)
	params := url.Values{
		"default_branch": {branch},
	}
	req, _ := http.NewRequest("PUT", u, strings.NewReader(params.Encode()))
	req.Header.Set("PRIVATE-TOKEN", token)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(body))
	}
	return nil
}

// listDestBranches lista las ramas actuales del proyecto destino.
func listDestBranches(host, token string, projectID int) ([]string, error) {
	u := fmt.Sprintf("%s/api/v4/projects/%d/repository/branches?per_page=100", host, projectID)
	req, _ := http.NewRequest("GET", u, nil)
	req.Header.Set("PRIVATE-TOKEN", token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var branches []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(body, &branches); err != nil {
		return nil, err
	}
	var names []string
	for _, b := range branches {
		names = append(names, b.Name)
	}
	return names, nil
}

// backupOriginRepo crea un mirror del repo origen en una carpeta dedicada por
// backup (backups/<grupo>/<repo>-<timestamp>/) con el .git y un README.md de
// recuperación adentro. Devuelve la ruta de la carpeta del backup.
func backupOriginRepo(cfg Config, originRepo string, logFn func(string)) (string, error) {
	stamp := time.Now().Format("20060102-150405")
	rootDir := cfg.BackupDir
	if rootDir == "" {
		rootDir = "backups"
	}
	groupDir := strings.ReplaceAll(cfg.OriginGroup, "/", string(os.PathSeparator))
	backupDir := filepath.Join(rootDir, groupDir, fmt.Sprintf("%s-%s", originRepo, stamp))
	if err := os.MkdirAll(backupDir, 0755); err != nil {
		return "", err
	}
	bareName := originRepo + ".git"
	dest := filepath.Join(backupDir, bareName)
	cloneURL := GitAuthURL(cfg.OriginHost, cfg.OriginToken, cfg.OriginGroup+"/"+originRepo)
	logFn(fmt.Sprintf("💾 Backup → %s", backupDir))
	cmd := exec.Command("git", "-c", "http.sslVerify=false", "clone", "--mirror", cloneURL, dest)
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("backup clone: %w: %s", err, strings.TrimSpace(string(out)))
	}
	readmePath := filepath.Join(backupDir, "README.md")
	if err := writeBackupReadme(readmePath, cfg, originRepo, bareName, stamp); err != nil {
		logFn(fmt.Sprintf("   ⚠️  README no escrito: %v", err))
	} else {
		logFn(fmt.Sprintf("   📝 README → %s", readmePath))
	}
	return backupDir, nil
}

// writeBackupReadme genera un archivo Markdown con los pasos para
// restaurar el repo desde el mirror clonado.
func writeBackupReadme(path string, cfg Config, originRepo, bareName, stamp string) error {
	originURL := fmt.Sprintf("%s/%s/%s.git",
		strings.TrimRight(cfg.OriginHost, "/"), cfg.OriginGroup, originRepo)
	body := fmt.Sprintf(`# Backup — %s

Backup creado el %s antes de migrar a %s.

- **Repo origen**: %s
- **Mirror local**: %s

## Restaurar a un servidor GitLab (cualquiera)

1. Crear el proyecto destino vacío en GitLab (vía UI o API).
2. Hacer push del mirror al nuevo destino:

`+"```bash"+`
cd %s
git remote set-url --push origin https://NUEVO_HOST/NUEVO_GRUPO/%s.git
git push --mirror -c http.sslVerify=false
`+"```"+`

## Inspeccionar localmente

`+"```bash"+`
cd %s
git log --all --oneline
git branch -a
git tag
`+"```"+`

## Convertir el mirror en un working tree normal

`+"```bash"+`
git clone %s ../%s-restored
`+"```"+`

## Notas

- El mirror contiene **todas** las ramas, tags y refs.
- Variables CI/CD y environments **no** están en el .git: revisar
  el log de migración para confirmar que se transfirieron al destino,
  o usar las pantallas de variables del gl-migrate para sincronizarlas.
- Si los tokens del .env vencen, regenerarlos en GitLab antes de hacer
  push del mirror a un nuevo destino.
`,
		originRepo,
		stamp,
		cfg.DestGroup,
		originURL,
		bareName,
		bareName,
		originRepo,
		bareName,
		bareName,
		originRepo,
	)
	return os.WriteFile(path, []byte(body), 0644)
}

// migrateEnvironments copia environments del proyecto origen al destino.
// Devuelve la cantidad de environments creados (los que ya existían se omiten).
func migrateEnvironments(cfg Config, originProjectID, destProjectID int, logFn func(string)) int {
	if cfg.OriginClient == nil || cfg.DestClient == nil {
		return 0
	}
	originEnvs, err := cfg.OriginClient.ListEnvironments(originProjectID)
	if err != nil {
		logFn(fmt.Sprintf("   ⚠️  No se pudo leer environments origen: %v", err))
		return 0
	}
	if len(originEnvs) == 0 {
		logFn("   ℹ️  Sin environments en origen")
		return 0
	}
	destEnvs, _ := cfg.DestClient.ListEnvironments(destProjectID)
	existing := map[string]bool{}
	for _, e := range destEnvs {
		existing[e.Name] = true
	}
	created := 0
	for _, e := range originEnvs {
		if existing[e.Name] {
			logFn(fmt.Sprintf("   ↺ Environment ya existe: %s", e.Name))
			continue
		}
		if err := cfg.DestClient.CreateEnvironment(destProjectID, e.Name, e.ExternalURL); err != nil {
			logFn(fmt.Sprintf("   ⚠️  Error creando env %s: %v", e.Name, err))
			continue
		}
		logFn(fmt.Sprintf("   ✚ Environment creado: %s", e.Name))
		created++
	}
	return created
}

// migrateVariables copia variables CI/CD del proyecto origen al destino.
// Las variables hidden no se pueden leer vía API y se omiten con warning.
func migrateVariables(cfg Config, originProjectID, destProjectID int, logFn func(string)) int {
	if cfg.OriginClient == nil || cfg.DestClient == nil {
		return 0
	}
	originVars, err := cfg.OriginClient.ListProjectVariables(originProjectID)
	if err != nil {
		logFn(fmt.Sprintf("   ⚠️  No se pudo leer variables origen: %v", err))
		return 0
	}
	if len(originVars) == 0 {
		logFn("   ℹ️  Sin variables CI/CD en origen")
		return 0
	}
	destVars, _ := cfg.DestClient.ListProjectVariables(destProjectID)
	existing := map[string]bool{}
	for _, v := range destVars {
		scope := v.EnvironmentScope
		if scope == "" {
			scope = "*"
		}
		existing[v.Key+"||"+scope] = true
	}
	created := 0
	for _, v := range originVars {
		if v.Hidden {
			logFn(fmt.Sprintf("   ⚠️  Variable hidden omitida (no legible vía API): %s", v.Key))
			continue
		}
		scope := v.EnvironmentScope
		if scope == "" {
			scope = "*"
		}
		if existing[v.Key+"||"+scope] {
			logFn(fmt.Sprintf("   ↺ Variable ya existe: %s [%s]", v.Key, scope))
			continue
		}
		vType := v.VariableType
		if vType == "" {
			vType = "env_var"
		}
		newVar := api.CIVariable{
			Key: v.Key, Value: v.Value, VariableType: vType,
			Protected: v.Protected, Masked: v.Masked, Hidden: v.Hidden,
			Raw: v.Raw, EnvironmentScope: scope, Description: v.Description,
		}
		if err := cfg.DestClient.CreateVariable(destProjectID, newVar); err != nil {
			logFn(fmt.Sprintf("   ⚠️  Error creando var %s: %v", v.Key, err))
			continue
		}
		logFn(fmt.Sprintf("   ✚ Variable creada: %s [%s]", v.Key, scope))
		created++
	}
	return created
}

// protectBranches protege las ramas indicadas en el proyecto destino.
// Solo intenta proteger ramas que efectivamente existen tras el push.
func protectBranches(cfg Config, destProjectID int, pushedBranches []string, logFn func(string)) []string {
	if cfg.DestClient == nil {
		return nil
	}
	pushed := map[string]bool{}
	for _, b := range pushedBranches {
		pushed[b] = true
	}
	var locked []string
	for _, b := range cfg.ProtectBranches {
		if !pushed[b] {
			logFn(fmt.Sprintf("   ↷ %s no fue migrada — no se protege", b))
			continue
		}
		if err := cfg.DestClient.ProtectBranch(destProjectID, b); err != nil {
			logFn(fmt.Sprintf("   ⚠️  Error protegiendo %s: %v", b, err))
			continue
		}
		logFn(fmt.Sprintf("   🔒 Protegida: %s", b))
		locked = append(locked, b)
	}
	return locked
}

// MigrateRepo ejecuta la migración completa de un repositorio.
// Orden:
//  1. Backup (opcional)
//  2. Crear o verificar proyecto destino
//  3. Migrar environments (opcional)
//  4. Migrar variables CI/CD (opcional)
//  5. Push de todas las ramas
//  6. Proteger ramas (opcional)
//
// originProjectID se usa para leer environments/variables del origen vía API.
// destName es el nombre destino (ej: "BackAuth"). Si está vacío, se deriva vía NewRepoName.
// logFn recibe líneas de progreso en tiempo real para mostrar en la TUI.
func MigrateRepo(cfg Config, originRepo string, originProjectID int, destName string, logFn func(string)) RepoResult {
	result := RepoResult{OriginName: originRepo}

	// 1. Calcular nombre destino (display) y path (URL lowercase)
	var newName string
	var err error
	if destName != "" {
		// Nombre sobrescrito manualmente (patrón desconocido editado por usuario)
		newName = destName
	} else {
		// Derivar automáticamente
		newName, err = NewRepoName(originRepo)
		if err != nil {
			result.Err = err
			return result
		}
	}
	destPath := strings.ToLower(newName)
	result.DestName = newName
	result.DestPath = destPath

	originURL := GitAuthURL(cfg.OriginHost, cfg.OriginToken, cfg.OriginGroup+"/"+originRepo)

	// 2. Backup origen (opcional, antes de tocar nada)
	if cfg.DoBackup {
		path, err := backupOriginRepo(cfg, originRepo, logFn)
		if err != nil {
			logFn(fmt.Sprintf("   ⚠️  Backup falló: %v", err))
		} else {
			result.BackupPath = path
		}
	}

	// 3. Obtener ramas disponibles en origen
	logFn("🔎 Consultando ramas en origen...")
	availBranches, err := getRemoteBranches(originURL)
	if err != nil {
		result.Err = fmt.Errorf("ls-remote: %w", err)
		return result
	}
	logFn(fmt.Sprintf("   Ramas: %s", strings.Join(availBranches, ", ")))

	// 4. Construir refspecs: TODAS las ramas disponibles en origen + tags
	var refspecs []string
	for _, b := range availBranches {
		refspecs = append(refspecs, fmt.Sprintf("+refs/heads/%s:refs/heads/%s", b, b))
	}
	refspecs = append(refspecs, "+refs/tags/*:refs/tags/*")

	// 5. Crear o verificar proyecto destino (lookup siempre por path lowercase)
	destProjectID, exists := projectExists(cfg.DestHost, cfg.DestToken, cfg.DestGroup, destPath)
	// origDefault recuerda la default original del destino para restaurarla
	// después del push. tempActive indica si dejamos la temporal en juego.
	var origDefault string
	var tempActive bool
	if exists {
		// Truco de la rama temporal: GitLab no permite borrar ni hacer force push
		// sobre la rama default. Cambiamos default a una rama temporal para liberar
		// la default real y poder operarla sin restricciones.
		curDefault, err := getDefaultBranch(cfg.DestHost, cfg.DestToken, destProjectID)
		if err != nil {
			logFn(fmt.Sprintf("   ⚠️  No se pudo leer default branch: %v", err))
		}
		if curDefault == tempDefaultBranch {
			// Recuperación de un run previo fallido: la default quedó en la temporal.
			// Buscamos otra rama y la usamos como referencia original.
			brs, _ := listDestBranches(cfg.DestHost, cfg.DestToken, destProjectID)
			for _, b := range brs {
				if b != tempDefaultBranch {
					curDefault = b
					break
				}
			}
		}
		origDefault = curDefault
		if origDefault != "" && origDefault != tempDefaultBranch {
			// Si quedó una temporal huérfana, intentar borrarla antes de recrearla.
			_ = deleteBranch(cfg.DestHost, cfg.DestToken, destProjectID, tempDefaultBranch)
			if err := createBranch(cfg.DestHost, cfg.DestToken, destProjectID, tempDefaultBranch, origDefault); err != nil {
				logFn(fmt.Sprintf("   ⚠️  No se pudo crear %s: %v", tempDefaultBranch, err))
			} else if err := setDefaultBranch(cfg.DestHost, cfg.DestToken, destProjectID, tempDefaultBranch); err != nil {
				logFn(fmt.Sprintf("   ⚠️  No se pudo cambiar default a %s: %v", tempDefaultBranch, err))
				_ = deleteBranch(cfg.DestHost, cfg.DestToken, destProjectID, tempDefaultBranch)
			} else {
				logFn(fmt.Sprintf("   🔀 Default temporal: %s (era %s)", tempDefaultBranch, origDefault))
				tempActive = true
			}
		}
		unprotectAllBranches(cfg.DestHost, cfg.DestToken, destProjectID, logFn)

		// Solo limpiamos ramas existentes si hay backup como red de seguridad.
		// Sin backup, dejamos las ramas tal cual y el push --force sobrescribe
		// las que coinciden — las que no existen en origen permanecen intactas.
		if cfg.DoBackup {
			logFn(fmt.Sprintf("♻️  %s ya existe — limpiando ramas (backup ✓)...", newName))
			branches, err := listDestBranches(cfg.DestHost, cfg.DestToken, destProjectID)
			if err != nil {
				logFn(fmt.Sprintf("   ⚠️  No se pudieron listar ramas: %v", err))
			} else {
				for _, b := range branches {
					if b == tempDefaultBranch {
						continue
					}
					logFn(fmt.Sprintf("   🗑  Eliminando: %s", b))
					if err := deleteBranch(cfg.DestHost, cfg.DestToken, destProjectID, b); err != nil {
						logFn(fmt.Sprintf("   ⚠️  Error eliminando %s: %v", b, err))
					}
				}
			}
		} else {
			logFn(fmt.Sprintf("♻️  %s ya existe — sin backup: NO se eliminan ramas/vars/envs (push --force sobrescribirá las coincidentes)", newName))
		}
	} else {
		logFn(fmt.Sprintf("📦 Creando proyecto %s (path=%s)...", newName, destPath))
		if err := createProject(cfg.DestHost, cfg.DestToken, newName, destPath, cfg.DestGroupID); err != nil {
			result.Err = fmt.Errorf("crear proyecto: %w", err)
			return result
		}
		logFn("✅ Proyecto creado")
		destProjectID, _ = projectExists(cfg.DestHost, cfg.DestToken, cfg.DestGroup, destPath)
		if destProjectID > 0 {
			unprotectAllBranches(cfg.DestHost, cfg.DestToken, destProjectID, logFn)
		}
	}

	// 6. Migrar environments (antes que variables porque las vars pueden referenciarlos)
	if cfg.MigrateEnvironments && destProjectID > 0 && originProjectID > 0 {
		logFn("🌐 Migrando environments...")
		result.EnvsCreated = migrateEnvironments(cfg, originProjectID, destProjectID, logFn)
	}

	// 7. Migrar variables CI/CD
	if cfg.MigrateVariables && destProjectID > 0 && originProjectID > 0 {
		logFn("🔑 Migrando variables CI/CD...")
		result.VarsCreated = migrateVariables(cfg, originProjectID, destProjectID, logFn)
	}

	// 8. Clonar bare en directorio temporal
	tmpDir, err := os.MkdirTemp("", "gl-migrate-*")
	if err != nil {
		result.Err = err
		return result
	}
	defer os.RemoveAll(tmpDir)

	bareDir := filepath.Join(tmpDir, originRepo+".git")
	logFn("📥 Clonando (--bare)...")
	cloneOut, cloneErr := exec.Command(
		"git", "-c", "http.sslVerify=false",
		"clone", "--bare", originURL, bareDir,
	).CombinedOutput()
	if cloneErr != nil {
		result.Err = fmt.Errorf("git clone: %s", strings.TrimSpace(string(cloneOut)))
		return result
	}
	logFn("✅ Clonado")

	// 9. Configurar remote destino (URL usa el path lowercase)
	destURL := GitAuthURL(cfg.DestHost, cfg.DestToken, cfg.DestGroup+"/"+destPath)
	if out, err := exec.Command("git", "-C", bareDir, "remote", "set-url", "origin", destURL).CombinedOutput(); err != nil {
		result.Err = fmt.Errorf("remote set-url: %s", strings.TrimSpace(string(out)))
		return result
	}

	// 10. Push selectivo por refspec
	logFn("📤 Enviando ramas al destino...")
	var pushErrors []string
	var lastErrDetail string
	for _, rs := range refspecs {
		logFn(fmt.Sprintf("   → %s", rs))
		out, err := exec.Command(
			"git", "-c", "http.sslVerify=false",
			"-C", bareDir, "push", "origin", rs, "--force",
		).CombinedOutput()
		if err != nil {
			outStr := strings.TrimSpace(string(out))
			if strings.Contains(rs, "tags") {
				logFn(fmt.Sprintf("   ℹ️  Tags: %s", outStr))
				continue
			}
			logFn(fmt.Sprintf("   ❌ Push falló: %s", outStr))
			pushErrors = append(pushErrors, rs)
			lastErrDetail = outStr
		}
	}

	if len(pushErrors) > 0 {
		result.Err = fmt.Errorf("push falló (%d rama(s)): %s", len(pushErrors), lastErrDetail)
		return result
	}

	// 11. Restaurar default branch original y eliminar la temporal
	if tempActive {
		targetDefault := origDefault
		pushedOrig := false
		for _, b := range availBranches {
			if b == origDefault {
				pushedOrig = true
				break
			}
		}
		if !pushedOrig && len(availBranches) > 0 {
			targetDefault = availBranches[0]
			logFn(fmt.Sprintf("   ℹ️  %s no estaba en origen — default → %s", origDefault, targetDefault))
		}
		if targetDefault != "" && targetDefault != tempDefaultBranch {
			if err := setDefaultBranch(cfg.DestHost, cfg.DestToken, destProjectID, targetDefault); err != nil {
				logFn(fmt.Sprintf("   ⚠️  No se pudo restaurar default a %s: %v", targetDefault, err))
			} else {
				logFn(fmt.Sprintf("   🔀 Default → %s", targetDefault))
			}
		}
		if err := deleteBranch(cfg.DestHost, cfg.DestToken, destProjectID, tempDefaultBranch); err != nil {
			logFn(fmt.Sprintf("   ⚠️  No se pudo borrar %s: %v", tempDefaultBranch, err))
		} else {
			logFn(fmt.Sprintf("   🗑  Temporal eliminada: %s", tempDefaultBranch))
		}
	}

	// 12. Proteger ramas (opcional, después del push)
	if cfg.ProtectAfter && destProjectID > 0 && len(cfg.ProtectBranches) > 0 {
		logFn("🔒 Protegiendo ramas...")
		result.BranchesLocked = protectBranches(cfg, destProjectID, availBranches, logFn)
	}

	logFn(fmt.Sprintf("✅ %s → %s completado", originRepo, newName))
	result.Migrated = true
	return result
}
