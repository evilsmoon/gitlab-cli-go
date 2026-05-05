// Package store gestiona la base de datos SQLite local de gl-migrate.
//
// Tablas y relaciones:
//
//	groups          — grupos GitLab por servidor
//	  └── repositories — repositorios, con estado de migración
//	        ├── environments — ambientes del repositorio con estado de sync
//	        └── ci_variables — variables CI/CD, ligadas a repo y opcionalmente a environment
//
// Cada tabla tiene sync_status ('unknown'|'active'|'deleted'|'not_found') y synced_at.
package store

import (
	"database/sql"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

// ─── Constantes de sync_status ────────────────────────────────────────────────

const (
	SyncUnknown  = "unknown"   // aún no sincronizado
	SyncActive   = "active"    // existe en GitLab y coincide
	SyncDeleted  = "deleted"   // eliminado en GitLab, pero persiste localmente
	SyncNotFound = "not_found" // no se encontró en GitLab (puede que nunca existió)
	SyncNew      = "new"       // existe localmente, pendiente de crear en GitLab
)

// ─── Tipos ────────────────────────────────────────────────────────────────────

// Group representa un grupo GitLab almacenado localmente.
type Group struct {
	ID        int
	ServerURL string
	GitlabID  int
	Name      string
	FullPath  string
	SyncedAt  *time.Time
}

// Repository representa un repositorio GitLab con estado de migración y sync.
type Repository struct {
	ID                int
	GroupID           *int
	ServerURL         string
	GitlabID          int
	Name              string
	Path              string
	PathWithNamespace string
	DefaultBranch     string
	Description       string
	Visibility        string
	// Migración
	Migrated       bool
	MigratedToURL  string
	MigratedToPath string
	MigratedAt     *time.Time
	// Sync
	SyncStatus string
	SyncedAt   *time.Time
}

// Environment representa un ambiente de un repositorio.
type Environment struct {
	ID          int
	RepoID      int
	GitlabID    int
	Name        string
	State       string
	ExternalURL string
	SyncStatus  string
	SyncedAt    *time.Time
}

// CIVariable espeja la estructura de variables CI/CD de GitLab.
type CIVariable struct {
	ID               int
	RepoID           *int   // FK → repositories.id (puede ser nil para datos legacy)
	EnvID            *int   // FK → environments.id (nil cuando scope = '*' o no resuelto)
	ServerURL        string
	ProjectID        int
	ProjectPath      string
	Key              string
	Value            string
	VariableType     string // env_var | file
	Protected        bool
	Masked           bool
	Hidden           bool
	Raw              bool
	EnvironmentScope string // * = todos los ambientes
	Description      string
	SyncStatus       string
	SyncedAt         *time.Time
}

// SyncResult resume el resultado de una operación de sincronización.
type SyncResult struct {
	Created  int
	Updated  int
	Deleted  int
	NotFound int
}

// ─── Migrations ───────────────────────────────────────────────────────────────

var migrations = []string{
	// v1 — tabla original de variables CI/CD
	`CREATE TABLE IF NOT EXISTS ci_variables (
		id                INTEGER PRIMARY KEY AUTOINCREMENT,
		server_url        TEXT    NOT NULL,
		project_id        INTEGER NOT NULL,
		project_path      TEXT    NOT NULL,
		key               TEXT    NOT NULL,
		value             TEXT    NOT NULL DEFAULT '',
		variable_type     TEXT    NOT NULL DEFAULT 'env_var',
		protected         INTEGER NOT NULL DEFAULT 0,
		masked            INTEGER NOT NULL DEFAULT 0,
		hidden            INTEGER NOT NULL DEFAULT 0,
		raw               INTEGER NOT NULL DEFAULT 1,
		environment_scope TEXT    NOT NULL DEFAULT '*',
		description       TEXT    NOT NULL DEFAULT '',
		UNIQUE(server_url, project_id, key, environment_scope)
	)`,

	// v2 — grupos
	`CREATE TABLE IF NOT EXISTS groups (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		server_url TEXT    NOT NULL,
		gitlab_id  INTEGER NOT NULL,
		name       TEXT    NOT NULL,
		full_path  TEXT    NOT NULL,
		synced_at  TEXT,
		UNIQUE(server_url, gitlab_id)
	)`,

	// v3 — repositorios con migración y sync
	`CREATE TABLE IF NOT EXISTS repositories (
		id                    INTEGER PRIMARY KEY AUTOINCREMENT,
		group_id              INTEGER REFERENCES groups(id) ON DELETE SET NULL,
		server_url            TEXT    NOT NULL,
		gitlab_id             INTEGER NOT NULL,
		name                  TEXT    NOT NULL,
		path                  TEXT    NOT NULL,
		path_with_namespace   TEXT    NOT NULL,
		default_branch        TEXT    NOT NULL DEFAULT '',
		description           TEXT    NOT NULL DEFAULT '',
		visibility            TEXT    NOT NULL DEFAULT '',
		migrated              INTEGER NOT NULL DEFAULT 0,
		migrated_to_url       TEXT    NOT NULL DEFAULT '',
		migrated_to_path      TEXT    NOT NULL DEFAULT '',
		migrated_at           TEXT,
		sync_status           TEXT    NOT NULL DEFAULT 'unknown',
		synced_at             TEXT,
		UNIQUE(server_url, gitlab_id)
	)`,

	// v4 — ambientes con sync
	`CREATE TABLE IF NOT EXISTS environments (
		id           INTEGER PRIMARY KEY AUTOINCREMENT,
		repo_id      INTEGER NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
		gitlab_id    INTEGER NOT NULL,
		name         TEXT    NOT NULL,
		state        TEXT    NOT NULL DEFAULT '',
		external_url TEXT    NOT NULL DEFAULT '',
		sync_status  TEXT    NOT NULL DEFAULT 'unknown',
		synced_at    TEXT,
		UNIQUE(repo_id, gitlab_id)
	)`,

	// v5 — columnas nuevas en ci_variables (repo_id, env_id, sync_status, synced_at)
	`ALTER TABLE ci_variables ADD COLUMN repo_id   INTEGER REFERENCES repositories(id) ON DELETE CASCADE`,
	`ALTER TABLE ci_variables ADD COLUMN env_id    INTEGER REFERENCES environments(id) ON DELETE SET NULL`,
	`ALTER TABLE ci_variables ADD COLUMN sync_status TEXT NOT NULL DEFAULT 'unknown'`,
	`ALTER TABLE ci_variables ADD COLUMN synced_at   TEXT`,
}

// ─── Store ────────────────────────────────────────────────────────────────────

// Visibilities es la lista de modos de visibilidad para CI variables.
var Visibilities = []string{"Visible", "Masked", "Masked + Hidden"}

// Store es el handle a la base de datos SQLite.
type Store struct{ db *sql.DB }

// Open abre (o crea) la base de datos y ejecuta las migrations pendientes.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}
	db.SetMaxOpenConns(1) // SQLite no soporta escrituras concurrentes

	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return s, nil
}

func (s *Store) migrate() error {
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS schema_version (
		version INTEGER PRIMARY KEY,
		applied_at TEXT NOT NULL
	)`); err != nil {
		return err
	}

	for i, sql := range migrations {
		v := i + 1
		var count int
		_ = s.db.QueryRow(`SELECT COUNT(*) FROM schema_version WHERE version = ?`, v).Scan(&count)
		if count > 0 {
			continue
		}
		if _, err := s.db.Exec(sql); err != nil {
			// ALTER TABLE en columna ya existente → ignorar silenciosamente
			if isColumnExistsErr(err) {
				_ = recordVersion(s.db, v)
				continue
			}
			return fmt.Errorf("migration v%d: %w", v, err)
		}
		if err := recordVersion(s.db, v); err != nil {
			return err
		}
	}
	return nil
}

func recordVersion(db *sql.DB, v int) error {
	_, err := db.Exec(`INSERT OR IGNORE INTO schema_version(version, applied_at) VALUES(?, ?)`,
		v, time.Now().UTC().Format(time.RFC3339))
	return err
}

func isColumnExistsErr(err error) bool {
	return err != nil && (contains(err.Error(), "duplicate column name") ||
		contains(err.Error(), "already exists"))
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(s) > 0 && indexStr(s, sub) >= 0)
}

func indexStr(s, sub string) int {
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func (s *Store) Close() { s.db.Close() }

// ─── Groups ───────────────────────────────────────────────────────────────────

// UpsertGroup inserta o actualiza un grupo.
func (s *Store) UpsertGroup(serverURL string, gitlabID int, name, fullPath string) (Group, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.Exec(`
		INSERT INTO groups(server_url, gitlab_id, name, full_path, synced_at)
		VALUES(?,?,?,?,?)
		ON CONFLICT(server_url, gitlab_id)
		DO UPDATE SET name=excluded.name, full_path=excluded.full_path, synced_at=excluded.synced_at`,
		serverURL, gitlabID, name, fullPath, now)
	if err != nil {
		return Group{}, err
	}
	var g Group
	err = s.db.QueryRow(`
		SELECT id, server_url, gitlab_id, name, full_path, synced_at
		FROM groups WHERE server_url=? AND gitlab_id=?`, serverURL, gitlabID).
		Scan(&g.ID, &g.ServerURL, &g.GitlabID, &g.Name, &g.FullPath, (*string)(nil))
	return g, err
}

// ListGroups devuelve todos los grupos de un servidor.
func (s *Store) ListGroups(serverURL string) ([]Group, error) {
	rows, err := s.db.Query(`
		SELECT id, server_url, gitlab_id, name, full_path FROM groups
		WHERE server_url=? ORDER BY full_path`, serverURL)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Group
	for rows.Next() {
		var g Group
		if err := rows.Scan(&g.ID, &g.ServerURL, &g.GitlabID, &g.Name, &g.FullPath); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, nil
}

// ─── Repositories ─────────────────────────────────────────────────────────────

// UpsertRepository inserta o actualiza un repositorio.
func (s *Store) UpsertRepository(serverURL string, groupID *int, gitlabID int,
	name, path, pathNS, defaultBranch, description, visibility string) (Repository, error) {

	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.Exec(`
		INSERT INTO repositories(group_id, server_url, gitlab_id, name, path,
			path_with_namespace, default_branch, description, visibility, sync_status, synced_at)
		VALUES(?,?,?,?,?,?,?,?,?,'active',?)
		ON CONFLICT(server_url, gitlab_id)
		DO UPDATE SET
			group_id=excluded.group_id, name=excluded.name, path=excluded.path,
			path_with_namespace=excluded.path_with_namespace,
			default_branch=excluded.default_branch, description=excluded.description,
			visibility=excluded.visibility, sync_status='active', synced_at=excluded.synced_at`,
		groupID, serverURL, gitlabID, name, path, pathNS, defaultBranch, description, visibility, now)
	if err != nil {
		return Repository{}, err
	}
	return s.GetRepository(serverURL, gitlabID)
}

// GetRepository devuelve un repositorio por server_url + gitlab_id.
func (s *Store) GetRepository(serverURL string, gitlabID int) (Repository, error) {
	var r Repository
	var groupID sql.NullInt64
	var migratedAt, syncedAt sql.NullString
	err := s.db.QueryRow(`
		SELECT id, group_id, server_url, gitlab_id, name, path, path_with_namespace,
		       default_branch, description, visibility,
		       migrated, migrated_to_url, migrated_to_path, migrated_at,
		       sync_status, synced_at
		FROM repositories WHERE server_url=? AND gitlab_id=?`, serverURL, gitlabID).
		Scan(&r.ID, &groupID, &r.ServerURL, &r.GitlabID,
			&r.Name, &r.Path, &r.PathWithNamespace,
			&r.DefaultBranch, &r.Description, &r.Visibility,
			&r.Migrated, &r.MigratedToURL, &r.MigratedToPath, &migratedAt,
			&r.SyncStatus, &syncedAt)
	if err != nil {
		return r, err
	}
	if groupID.Valid {
		id := int(groupID.Int64)
		r.GroupID = &id
	}
	if migratedAt.Valid {
		t, _ := time.Parse(time.RFC3339, migratedAt.String)
		r.MigratedAt = &t
	}
	return r, nil
}

// ListRepositories devuelve repositorios de un grupo (groupID=0 → todos del servidor).
func (s *Store) ListRepositories(serverURL string, groupID int) ([]Repository, error) {
	var rows *sql.Rows
	var err error
	if groupID == 0 {
		rows, err = s.db.Query(`
			SELECT id, group_id, server_url, gitlab_id, name, path, path_with_namespace,
			       default_branch, description, visibility,
			       migrated, migrated_to_url, migrated_to_path, sync_status
			FROM repositories WHERE server_url=? ORDER BY path`, serverURL)
	} else {
		rows, err = s.db.Query(`
			SELECT id, group_id, server_url, gitlab_id, name, path, path_with_namespace,
			       default_branch, description, visibility,
			       migrated, migrated_to_url, migrated_to_path, sync_status
			FROM repositories WHERE server_url=? AND group_id=? ORDER BY path`,
			serverURL, groupID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Repository
	for rows.Next() {
		var r Repository
		var gid sql.NullInt64
		if err := rows.Scan(&r.ID, &gid, &r.ServerURL, &r.GitlabID,
			&r.Name, &r.Path, &r.PathWithNamespace,
			&r.DefaultBranch, &r.Description, &r.Visibility,
			&r.Migrated, &r.MigratedToURL, &r.MigratedToPath, &r.SyncStatus); err != nil {
			return nil, err
		}
		if gid.Valid {
			id := int(gid.Int64)
			r.GroupID = &id
		}
		out = append(out, r)
	}
	return out, nil
}

// SetMigrated marca un repositorio como migrado.
func (s *Store) SetMigrated(serverURL string, gitlabID int, destURL, destPath string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.Exec(`
		UPDATE repositories SET migrated=1, migrated_to_url=?, migrated_to_path=?, migrated_at=?
		WHERE server_url=? AND gitlab_id=?`, destURL, destPath, now, serverURL, gitlabID)
	return err
}

// SyncRepositories sincroniza la lista de proyectos de GitLab con los repositorios locales.
// Marca como 'deleted' los que ya no aparecen en la API.
func (s *Store) SyncRepositories(serverURL string, groupID *int,
	projects []struct {
		GitlabID          int
		Name              string
		Path              string
		PathWithNamespace string
		DefaultBranch     string
		Description       string
		Visibility        string
	}) (SyncResult, error) {

	seenIDs := map[int]bool{}
	var res SyncResult

	for _, p := range projects {
		_, err := s.UpsertRepository(serverURL, groupID, p.GitlabID,
			p.Name, p.Path, p.PathWithNamespace, p.DefaultBranch, p.Description, p.Visibility)
		if err != nil {
			return res, err
		}
		seenIDs[p.GitlabID] = true
		res.Created++ // simplificado; podría distinguir created vs updated
	}

	// Marcar como deleted los que no aparecieron
	rows, err := s.db.Query(`SELECT gitlab_id FROM repositories WHERE server_url=?`, serverURL)
	if err != nil {
		return res, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return res, err
		}
		if !seenIDs[id] {
			_, _ = s.db.Exec(`UPDATE repositories SET sync_status='deleted' WHERE server_url=? AND gitlab_id=?`,
				serverURL, id)
			res.Deleted++
		}
	}
	return res, nil
}

// ─── Environments ─────────────────────────────────────────────────────────────

// UpsertEnvironment inserta o actualiza un ambiente de un repositorio.
func (s *Store) UpsertEnvironment(repoID, gitlabID int, name, state, externalURL string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.Exec(`
		INSERT INTO environments(repo_id, gitlab_id, name, state, external_url, sync_status, synced_at)
		VALUES(?,?,?,?,?,'active',?)
		ON CONFLICT(repo_id, gitlab_id)
		DO UPDATE SET name=excluded.name, state=excluded.state,
			external_url=excluded.external_url, sync_status='active', synced_at=excluded.synced_at`,
		repoID, gitlabID, name, state, externalURL, now)
	return err
}

// ListEnvironments devuelve los ambientes de un repositorio local.
func (s *Store) ListEnvironments(repoID int) ([]Environment, error) {
	rows, err := s.db.Query(`
		SELECT id, repo_id, gitlab_id, name, state, external_url, sync_status
		FROM environments WHERE repo_id=? ORDER BY name`, repoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Environment
	for rows.Next() {
		var e Environment
		if err := rows.Scan(&e.ID, &e.RepoID, &e.GitlabID, &e.Name, &e.State, &e.ExternalURL, &e.SyncStatus); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

// GetEnvironmentID devuelve el id local de un ambiente dado su repo_id y nombre.
func (s *Store) GetEnvironmentID(repoID int, name string) (int, bool) {
	var id int
	err := s.db.QueryRow(`SELECT id FROM environments WHERE repo_id=? AND name=?`, repoID, name).Scan(&id)
	return id, err == nil
}

// SyncEnvironments sincroniza ambientes desde la API con la tabla local.
// Devuelve conteos de creados/actualizados, no encontrados (en DB pero no en API) y eliminados.
func (s *Store) SyncEnvironments(repoID int, apiEnvs []struct {
	GitlabID    int
	Name        string
	State       string
	ExternalURL string
}) (SyncResult, error) {

	seenIDs := map[int]bool{}
	var res SyncResult

	for _, e := range apiEnvs {
		if err := s.UpsertEnvironment(repoID, e.GitlabID, e.Name, e.State, e.ExternalURL); err != nil {
			return res, err
		}
		seenIDs[e.GitlabID] = true
		res.Created++
	}

	// Marcar como deleted los que ya no existen
	rows, err := s.db.Query(`SELECT gitlab_id FROM environments WHERE repo_id=?`, repoID)
	if err != nil {
		return res, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return res, err
		}
		if !seenIDs[id] {
			_, _ = s.db.Exec(`UPDATE environments SET sync_status='deleted' WHERE repo_id=? AND gitlab_id=?`,
				repoID, id)
			res.Deleted++
		}
	}
	return res, nil
}

// ─── CI Variables ─────────────────────────────────────────────────────────────

// ListByProject devuelve todas las variables de un proyecto.
func (s *Store) ListByProject(serverURL string, projectID int) ([]CIVariable, error) {
	rows, err := s.db.Query(`
		SELECT id, COALESCE(repo_id, 0), COALESCE(env_id, 0),
		       server_url, project_id, project_path, key, value,
		       variable_type, protected, masked, hidden, raw,
		       environment_scope, description,
		       COALESCE(sync_status, 'unknown')
		FROM ci_variables
		WHERE server_url = ? AND project_id = ?
		ORDER BY key, environment_scope`, serverURL, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var vars []CIVariable
	for rows.Next() {
		var v CIVariable
		var repoID, envID int
		if err := rows.Scan(
			&v.ID, &repoID, &envID,
			&v.ServerURL, &v.ProjectID, &v.ProjectPath,
			&v.Key, &v.Value, &v.VariableType,
			&v.Protected, &v.Masked, &v.Hidden, &v.Raw,
			&v.EnvironmentScope, &v.Description, &v.SyncStatus,
		); err != nil {
			return nil, err
		}
		if repoID > 0 {
			v.RepoID = &repoID
		}
		if envID > 0 {
			v.EnvID = &envID
		}
		vars = append(vars, v)
	}
	return vars, nil
}

// Upsert inserta o actualiza una variable CI/CD.
func (s *Store) Upsert(v CIVariable) error {
	vType := v.VariableType
	if vType == "" {
		vType = "env_var"
	}
	scope := v.EnvironmentScope
	if scope == "" {
		scope = "*"
	}
	status := v.SyncStatus
	if status == "" {
		status = SyncUnknown
	}
	now := time.Now().UTC().Format(time.RFC3339)

	// Resolver env_id por nombre de scope si tenemos repo_id
	var envID *int
	if v.RepoID != nil && scope != "*" {
		if eid, ok := s.GetEnvironmentID(*v.RepoID, scope); ok {
			envID = &eid
		}
	}
	if v.EnvID != nil {
		envID = v.EnvID
	}

	_, err := s.db.Exec(`
		INSERT INTO ci_variables(
			repo_id, env_id, server_url, project_id, project_path, key, value,
			variable_type, protected, masked, hidden, raw,
			environment_scope, description, sync_status, synced_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(server_url, project_id, key, environment_scope)
		DO UPDATE SET
			repo_id=COALESCE(excluded.repo_id, repo_id),
			env_id=COALESCE(excluded.env_id, env_id),
			value=excluded.value,
			variable_type=excluded.variable_type,
			protected=excluded.protected, masked=excluded.masked,
			hidden=excluded.hidden, raw=excluded.raw,
			description=excluded.description,
			sync_status=excluded.sync_status,
			synced_at=excluded.synced_at`,
		v.RepoID, envID,
		v.ServerURL, v.ProjectID, v.ProjectPath, v.Key, v.Value,
		vType, boolInt(v.Protected), boolInt(v.Masked), boolInt(v.Hidden), boolInt(v.Raw),
		scope, v.Description, status, now,
	)
	return err
}

// Delete elimina una variable por su id local.
func (s *Store) Delete(id int) error {
	_, err := s.db.Exec(`DELETE FROM ci_variables WHERE id = ?`, id)
	return err
}

// SyncCIVariables sincroniza variables desde la API con la tabla local.
// Marca como 'deleted' las que ya no existen en GitLab; marca 'new' las que están
// solo en local; marca 'active' las que coinciden.
// Devuelve un SyncResult con los conteos.
func (s *Store) SyncCIVariables(serverURL string, projectID int, apiVars []struct {
	Key              string
	Value            string
	VariableType     string
	Protected        bool
	Masked           bool
	Hidden           bool
	Raw              bool
	EnvironmentScope string
	Description      string
}) (SyncResult, error) {

	var res SyncResult
	now := time.Now().UTC().Format(time.RFC3339)

	// Índice de lo que vino de API
	apiIdx := map[string]struct{}{}
	for _, av := range apiVars {
		scope := av.EnvironmentScope
		if scope == "" {
			scope = "*"
		}
		apiIdx[av.Key+"||"+scope] = struct{}{}
	}

	// Upsert todos los de la API como 'active'
	for _, av := range apiVars {
		scope := av.EnvironmentScope
		if scope == "" {
			scope = "*"
		}
		vType := av.VariableType
		if vType == "" {
			vType = "env_var"
		}
		_, err := s.db.Exec(`
			INSERT INTO ci_variables(
				server_url, project_id, project_path, key, value,
				variable_type, protected, masked, hidden, raw,
				environment_scope, description, sync_status, synced_at)
			VALUES(?,?,
				(SELECT COALESCE(project_path, ?) FROM ci_variables WHERE server_url=? AND project_id=? LIMIT 1),
				?,?,?,?,?,?,?,?,?,?,'active',?)
			ON CONFLICT(server_url, project_id, key, environment_scope)
			DO UPDATE SET
				value=excluded.value, variable_type=excluded.variable_type,
				protected=excluded.protected, masked=excluded.masked,
				hidden=excluded.hidden, raw=excluded.raw,
				description=excluded.description,
				sync_status='active', synced_at=excluded.synced_at`,
			serverURL, projectID, "", serverURL, projectID,
			av.Key, av.Value, vType,
			boolInt(av.Protected), boolInt(av.Masked), boolInt(av.Hidden), boolInt(av.Raw),
			scope, av.Description, now)
		if err != nil {
			return res, err
		}
		res.Created++
	}

	// Marcar como 'deleted' o 'not_found' las locales que no están en API
	rows, err := s.db.Query(`
		SELECT key, environment_scope FROM ci_variables
		WHERE server_url=? AND project_id=?`, serverURL, projectID)
	if err != nil {
		return res, err
	}
	defer rows.Close()
	for rows.Next() {
		var key, scope string
		if err := rows.Scan(&key, &scope); err != nil {
			return res, err
		}
		if _, found := apiIdx[key+"||"+scope]; !found {
			_, _ = s.db.Exec(`
				UPDATE ci_variables SET sync_status='deleted', synced_at=?
				WHERE server_url=? AND project_id=? AND key=? AND environment_scope=?`,
				now, serverURL, projectID, key, scope)
			res.Deleted++
		}
	}
	return res, nil
}

// ─── helpers ──────────────────────────────────────────────────────────────────

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
