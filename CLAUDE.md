# gl-migrate — Contexto para Claude Code

## Qué es este proyecto

TUI interactiva en Go para migrar repositorios entre servidores GitLab distintos,
renombrando los repos según un patrón corporativo definido.
Usa **Bubbletea** (state machine TUI) + **Lipgloss** (estilos) + API GitLab v4.

**Servidores reales:**
- Origen:  `https://gitlab.citytech.ec`
- Destino: `https://gitads.aseguradoradelsur.com`  ← usa certificado SSL corporativo (no verificar)

---

## Estructura de archivos

```
cmd/main.go              ← TUI completa: state machine, vistas, handlers de teclado
internal/api/gitlab.go   ← Cliente HTTP GitLab API v4 (paginado, token PRIVATE-TOKEN)
internal/migrator/migrator.go  ← Lógica git: clone bare, push refspecs, API crear/limpiar proyecto
.env                     ← Tokens y URLs (no commitear)
.env.example             ← Plantilla del .env
```

---

## Flujo de pantallas (state machine)

```
stepConfig
  → stepLoadOriginGroups  (async)
  → stepSelectOriginGroup (autocomplete filtrable)
  → stepLoadRepos         (async)
  → stepSelectRepos       (multi-select con Space / a=todo)
  → stepLoadDestGroups    (async)
  → stepSelectDestGroup   (autocomplete filtrable)
  → stepFinalReview       (revisión con origin→dest, deselección final)
  → stepCheckingExisting  (async: carga ramas origen+destino por API)
  → stepConfirmExisting   (per-repo: comparativo de ramas, [l]/[m] proceder, [n] omitir)
  → stepMigrating         (async: logs en tiempo real)
  → stepDone              (resumen ✅⚠❌)
```

**ESC navega hacia atrás** en todos los pasos hasta `stepConfig`.

---

## Reglas de renombrado (`internal/migrator/migrator.go → NewRepoName`)

| Origen                     | Destino                   | Regla                    |
|----------------------------|---------------------------|--------------------------|
| `mf-portal`                | `FrontPortal`             | `mf-` → `Front`         |
| `ms-auth`                  | `BackAuth`                | `ms-` → `Back`          |
| `ms-accounting-ledger`     | `BackAccountingLedger`    | `ms-accounting-` → `BackAccounting` |
| `lib-database`             | `LibDatabase`             | `lib-` → `Lib`          |
| Otro patrón                | error "(patrón desconocido)" | no seleccionable en TUI |

`toCamel("my-name")` → `"MyName"` (split por `-`, capitalize cada parte).

---

## Ramas configuradas (vars globales en `cmd/main.go`)

```go
requiredBranches = []string{"main", "quality", "pre-production", "development"}
extraBranches    = []string{"develop", "staging"}
```

- **Requeridas**: se migran siempre; si faltan en origen → `⚠ MissingBranches` en resultado
- **Extra**: se migran solo si existen en origen

---

## Proceso de migración por repo (`MigrateRepo`)

1. Calcular nombre destino con `NewRepoName`
2. `git -c http.sslVerify=false ls-remote --heads` → lista ramas origen
3. Detectar ramas requeridas faltantes
4. Construir refspecs solo para ramas que existen
5. Si **existe** en destino:
   - `unprotectAllBranches` (DELETE `/protected_branches/:name` por cada una)
   - Eliminar todas las ramas vía API
6. Si **no existe**: `createProject` con `name` Y `path` (crítico: sin `path` GitLab lowercase-iza la URL)
   - Luego también `unprotectAllBranches` sobre el proyecto recién creado
7. `git -c http.sslVerify=false clone --bare originURL bareDir`
8. `git remote set-url origin destURL`
9. Push por cada refspec con `git -c http.sslVerify=false push origin RS --force`
10. Si algún push falla → `result.Err` con mensaje real de git (no solo el refspec)

**IMPORTANTE**: Siempre usar `-c http.sslVerify=false` en todos los comandos git —
el servidor destino usa certificado SSL corporativo no reconocido por defecto.

**IMPORTANTE**: `createProject` debe mandar `path=name` además de `name=name`.
GitLab sin `path` explícito convierte `BackAuth` → `backauth` en la URL, rompiendo el push.

**IMPORTANTE**: No usar `--mirror` en el clone. Un repo clonado con `--mirror` no acepta
push por refspecs (`fatal: --mirror can't be combined with refspecs`). Usar `--bare`.

---

## Patrones de código importantes

### Comandos git con SSL deshabilitado
```go
exec.Command("git", "-c", "http.sslVerify=false", "clone", "--bare", originURL, bareDir)
exec.Command("git", "-c", "http.sslVerify=false", "-C", bareDir, "push", "origin", rs, "--force")
```

### Construir slice combinado SIN mutar el global
```go
// MAL: append(requiredBranches, extraBranches...) puede mutar el backing array
// BIEN:
all := make([]string, 0, len(requiredBranches)+len(extraBranches))
all = append(all, requiredBranches...)
all = append(all, extraBranches...)
```

### Encodar paths para API GitLab
```go
encoded := strings.ReplaceAll(groupPath+"/"+repoName, "/", "%2F")
// o usar: url.PathEscape para ramas
```

### Leer `.env` sin dependencias
```go
env := loadEnv(".env")           // lee .env del directorio actual
value := envOr(env, "KEY", "default")
```

---

## Variables de entorno (`.env`)

```
ORIGIN_URL=https://gitlab.citytech.ec
ORIGIN_TOKEN=glpat-xxxx
DEST_URL=https://gitads.aseguradoradelsur.com
DEST_TOKEN=glpat-yyyy
```

Se cargan en `newModel()` como valores por defecto de los inputs de configuración.
Los tokens aparecen enmascarados con `•` en la TUI.

---

## Comandos de build

```bash
make build     # compila → gl-migrate.exe (Windows)
make run       # go run directo
make tidy      # go mod tidy
make release   # cross-compile linux/darwin/windows en dist/
go build -o gl-migrate.exe ./cmd/...   # equivalente manual
```

---

## Bugs conocidos ya corregidos (no re-introducir)

| Bug | Archivo | Fix aplicado |
|-----|---------|--------------|
| `--mirror` incompatible con refspecs | migrator.go | Cambiar a `--bare` |
| `createProject` sin `path` → GitLab lowercase-iza URL | migrator.go | Agregar `"path": {name}` en params |
| Push falla silenciosamente (Migrated=true igual) | migrator.go | Trackear errores, setear `result.Err` |
| SSL rechazado en destino corporativo | migrator.go | `-c http.sslVerify=false` en todos los git |
| `append` sobre slice global de ramas | migrator.go y main.go | Construir slice nuevo con `make` |
| `destSet` declarado y nunca leído | main.go | Eliminado |
| `stepConfirmExisting` sin ESC | main.go | ESC regresa a `stepFinalReview` |
| Hint "Esc volver" en pantalla inicial | main.go | Eliminado |

---

## Permisos de token requeridos

El token destino necesita **Maintainer** o **Owner** en el grupo destino para:
- Crear proyectos
- Eliminar ramas protegidas (`DELETE /protected_branches/:name`)
- Force push

El token origen necesita al menos **Reporter** para leer repos y ramas.

---

## Dependencias Go

```
github.com/charmbracelet/bubbletea  v0.26.6   ← TUI framework
github.com/charmbracelet/bubbles    v0.18.0   ← textinput, spinner
github.com/charmbracelet/lipgloss   v0.12.1   ← estilos ANSI
```

Sin dependencias externas para parsing de `.env` ni cliente GitLab — todo implementado inline.
