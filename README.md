# gl-migrate

TUI interactiva para migrar repositorios entre grupos GitLab, con renombrado automático según convención corporativa.

Construida con [Bubbletea](https://github.com/charmbracelet/bubbletea) + [Lipgloss](https://github.com/charmbracelet/lipgloss).

---

## Requisitos

- Go 1.22+
- `git` instalado y disponible en el PATH
- Token GitLab con rol **Maintainer** o **Owner** en el grupo destino

---

## Instalación

```bash
# Compilar
make build

# O instalar en $GOPATH/bin
make install
```

---

## Configuración (`.env`)

Copia `.env.example` como `.env` y completa los tokens:

```bash
cp .env.example .env
```

```env
ORIGIN_URL=https://gitlab.citytech.ec
ORIGIN_TOKEN=glpat-xxxxxxxxxxxxxxxxxxxx

DEST_URL=https://gitads.aseguradoradelsur.com
DEST_TOKEN=glpat-yyyyyyyyyyyyyyyyyyyy
```

Los campos se cargan automáticamente al iniciar. Si no existe el `.env`, los puedes escribir directamente en la pantalla de configuración.

---

## Uso

```bash
./gl-migrate.exe        # Windows
./gl-migrate            # Linux / macOS
```

---

## Flujo paso a paso

```
1. Configuración
   ─────────────────────────────────────────────
   Servidor origen   https://gitlab.citytech.ec
   Token origen      ••••••••••••••••••••
   Servidor destino  https://gitads.aseguradoradelsur.com
   Token destino     ••••••••••••••••••••

   Tab / ↑↓ navegar entre campos   Enter confirmar

2. Grupo ORIGEN  (autocompletado en tiempo real)
   ─────────────────────────────────────────────
   Escribe parte del path del grupo para filtrar:
     neocore/core
     neocore/front
     ...

   ↑↓ navegar   Enter seleccionar   Esc volver

3. Selección de repositorios
   ─────────────────────────────────────────────
   [ ] ms-auth                → BackAuth
   [✓] ms-integrations        → BackIntegrations
   [ ] mf-portal              → FrontPortal
   [✓] ms-accounting-ledger   → BackAccountingLedger

   ↑↓/jk mover   Espacio marcar   a todo/nada   Enter continuar   Esc volver

4. Grupo DESTINO  (autocompletado igual que origen)

5. Revisión final
   ─────────────────────────────────────────────
   Lista de repos seleccionados con origin → destino.
   Puedes desmarcar los que NO quieres migrar en esta última instancia.

   ↑↓/jk mover   Espacio marcar/desmarcar   Enter migrar   Esc volver

6. Detalle por repositorio (confirmación)
   ─────────────────────────────────────────────
   Para cada repo muestra:

   ✨ Repo nuevo — se creará          (o ⚠ Repo ya existe en destino)
   ms-integrations  →  BackIntegrations

   Ramas en ORIGEN:                  Ramas en DESTINO (actuales):
     ✓ main                            ✓ main
     ✓ develop                         ✗ old-feature
     ✓ quality

   Se eliminarán: old-feature
   Se migrarán:   main, develop, quality
   Faltantes:     pre-production

   [m] crear y migrar    [n] omitir       (repos nuevos)
   [l] limpiar y migrar  [n] omitir       (repos existentes)

   Esc volver a revisión final

7. Migración en tiempo real
   ─────────────────────────────────────────────
   🔎 Consultando ramas en origen...
      Ramas: main, develop, quality
   🔓 Desprotegida: main
   🗑  Eliminando: old-feature
   📥 Clonando (--bare)...
   ✅ Clonado
   📤 Enviando ramas al destino...
      → +refs/heads/main:refs/heads/main
      → +refs/heads/develop:refs/heads/develop
   ✅ ms-integrations → BackIntegrations completado

8. Resumen final
   ─────────────────────────────────────────────
   ✓   ms-integrations    → BackIntegrations
   ⚠   ms-auth            → BackAuth  (faltaban: pre-production)
   ❌  mf-portal           → error: ...

   ✅ 2 ok   ⚠ 1 advertencias   ❌ 0 fallidos
```

---

## Reglas de renombrado

| Patrón origen            | Nombre destino          |
|--------------------------|-------------------------|
| `mf-nombre`              | `FrontNombre`           |
| `ms-nombre`              | `BackNombre`            |
| `ms-accounting-nombre`   | `BackAccountingNombre`  |
| Otro patrón              | *(no migrable — aparece en rojo)* |

Ejemplos:

| Origen                   | Destino                 |
|--------------------------|-------------------------|
| `mf-portal`              | `FrontPortal`           |
| `ms-auth`                | `BackAuth`              |
| `ms-api-gateway`         | `BackApiGateway`        |
| `ms-accounting-ledger`   | `BackAccountingLedger`  |
| `ms-accounting-reports`  | `BackAccountingReports` |

---

## Ramas migradas

**Requeridas** — se migran siempre; si no existen en origen aparece advertencia `⚠`:
- `main`
- `quality`
- `pre-production`
- `development`

**Extra** — se migran solo si existen en origen:
- `develop`
- `staging`

Para modificarlas edita las variables en `cmd/main.go`:

```go
requiredBranches = []string{"main", "quality", "pre-production", "development"}
extraBranches    = []string{"develop", "staging"}
```

---

## Comportamiento con repos existentes

Cuando el repo **ya existe** en el destino y confirmas con `[l]`:

1. Se desprotegen todas las ramas protegidas (necesario para force push)
2. Se eliminan todas las ramas actuales del repo destino
3. Se clona el repo origen con `git clone --bare`
4. Se hace push solo de las ramas requeridas + extra que existan en origen

Cuando el repo **no existe**:

1. Se crea el proyecto vía API con el nombre destino
2. Se desprotegen las ramas (por si el grupo tiene protección por defecto)
3. Se clona y se pushean las ramas

---

## Notas técnicas

- Todos los comandos git usan `-c http.sslVerify=false` para servidores con certificados corporativos
- El push es selectivo por refspec (`--force`), no un mirror completo
- Los tokens se leen del `.env` y nunca se muestran en texto plano (modo password `•`)
- El `.env` está en `.gitignore` — nunca se commitea

---

## Estructura del proyecto

```
gl-migrate/
├── cmd/
│   └── main.go              ← TUI (Bubbletea): state machine, vistas, handlers
├── internal/
│   ├── api/
│   │   └── gitlab.go        ← Cliente GitLab API v4 (grupos, proyectos, ramas)
│   └── migrator/
│       └── migrator.go      ← Lógica de migración: clone, push, crear/limpiar proyecto
├── .env                     ← Tokens (no en git)
├── .env.example             ← Plantilla
├── .gitignore
├── go.mod
├── Makefile
├── CLAUDE.md                ← Contexto para Claude Code
└── README.md
```

---

## Makefile

```bash
make build     # Compila → gl-migrate / gl-migrate.exe
make run       # Ejecuta directamente con go run
make tidy      # go mod tidy
make release   # Cross-compila para Linux, macOS y Windows en dist/
```
