package guide

import (
	"fmt"
	"strings"

	st "gl-migrate/cmd/ui/atoms/styles"
)

// guideLines devuelve el contenido completo de la guía como slice de líneas ya estilizadas.
func guideLines() []string {
	sep60 := st.Dim.Render("  " + strings.Repeat("─", 60))
	sep40 := st.Dim.Render("  " + strings.Repeat("─", 40))

	h := func(s string) string { return st.Subtitle.Render("  " + s) }
	h2 := func(s string) string { return st.Accent.Render("  ▸ " + s) }
	warn := func(s string) string { return st.Warn.Render("  ⚠  " + s) }
	tip := func(s string) string { return st.Check.Render("  ✓  " + s) }
	dim := func(s string) string { return st.Dim.Render("  " + s) }
	code := func(s string) string { return st.Menu.Render("      " + s) }
	normal := func(s string) string { return "  " + s }

	return []string{
		"",
		h("CONTEXTO"),
		sep40,
		normal("Se está migrando de:"),
		"",
		st.Warn.Render("    Anterior: ") + "https://gitlab.citytech.ec/neocore",
		st.Check.Render("    Nuevo:    ") + "https://gitads.aseguradoradelsur.com/neocore",
		"",
		normal("En algunos casos también cambia el nombre del repositorio:"),
		dim("  Ejemplo: ms-logs  →  BackLogs"),
		"",
		sep60,
		h("QUÉ CAMBIA REALMENTE"),
		sep40,
		"",
		tip("El código local sigue siendo el mismo."),
		tip("El historial Git NO se pierde."),
		tip("Las ramas locales siguen existiendo."),
		warn("Solo cambia la URL a la que haces fetch, pull y push."),
		"",
		dim("La carpeta local NO necesita recrearse."),
		dim("En la mayoría de casos, solo se actualiza la referencia remota."),
		"",
		sep60,
		h("RIESGOS COMUNES"),
		sep40,
		"",
		warn("Alguien sigue haciendo push al repo viejo."),
		warn("Las ramas quedan apuntando al remoto anterior."),
		warn("El nuevo repo no tiene todas las ramas o tags."),
		warn("Se hacen merges durante la migración."),
		"",
		sep60,
		h("REGLAS ANTES DE MIGRAR"),
		sep40,
		"",
		h2("1. Definir fecha y hora de corte"),
		dim("   A partir de ese momento no se trabaja contra el repo viejo."),
		"",
		h2("2. Todos deben subir sus cambios pendientes"),
		"",
		code("git status"),
		code("git add ."),
		code("git commit -m \"WIP antes de migración\""),
		code("git push origin <rama>"),
		"",
		h2("3. Confirmar la rama principal del nuevo repo"),
		dim("   Validar si será: main / master / develop"),
		"",
		h2("4. Evitar merges durante la migración"),
		dim("   No merges, no rebase, no ramas nuevas en el repo viejo."),
		"",
		sep60,
		h("ESCENARIO 1 — Solo cambia el dominio"),
		sep40,
		"",
		dim("  Antes: https://gitlab.citytech.ec/neocore/ms-logs.git"),
		dim("  Después: https://gitads.aseguradoradelsur.com/neocore/ms-logs.git"),
		"",
		code("git remote set-url origin https://gitads.aseguradoradelsur.com/neocore/ms-logs.git"),
		code("git remote -v"),
		code("git fetch origin"),
		code("git pull"),
		code("git push"),
		"",
		sep60,
		h("ESCENARIO 2 — Cambia dominio Y nombre del repositorio"),
		sep40,
		"",
		dim("  Antes: https://gitlab.citytech.ec/neocore/ms-logs.git"),
		dim("  Después: https://gitads.aseguradoradelsur.com/neocore/BackLogs.git"),
		"",
		code("git remote set-url origin https://gitads.aseguradoradelsur.com/neocore/BackLogs.git"),
		code("git remote -v"),
		code("git fetch origin"),
		"",
		sep60,
		h("ESTRATEGIA MÁS SEGURA — Conservar el remote viejo"),
		sep40,
		"",
		tip("Conservar el repo viejo temporalmente como old-origin evita perder trabajo."),
		"",
		h2("Paso 1 — Renombrar el remote actual"),
		code("git remote rename origin old-origin"),
		"",
		h2("Paso 2 — Agregar el nuevo origin"),
		code("git remote add origin https://gitads.aseguradoradelsur.com/neocore/BackLogs.git"),
		"",
		h2("Paso 3 — Verificar"),
		code("git remote -v"),
		"",
		dim("  Resultado esperado:"),
		dim("  old-origin  https://gitlab.citytech.ec/neocore/ms-logs.git"),
		dim("  origin      https://gitads.aseguradoradelsur.com/neocore/BackLogs.git"),
		"",
		h2("Cuando todo este estable"),
		code("git remote remove old-origin"),
		"",
		sep60,
		h("VALIDACIONES POSTERIORES"),
		sep40,
		"",
		h2("Ver ramas remotas"),
		code("git branch -r"),
		"",
		h2("Traer todo de los remotos"),
		code("git fetch --all"),
		"",
		h2("Revisar tracking de ramas"),
		code("git branch -vv"),
		"",
		h2("Corregir upstream si hace falta"),
		code("git branch --set-upstream-to=origin/develop develop"),
		code("git branch --set-upstream-to=origin/main main"),
		code("git branch --set-upstream-to=origin/quality quality"),
		code("git branch --set-upstream-to=origin/pre-production pre-production"),
		"",
		sep60,
		h("PROBLEMAS COMUNES"),
		sep40,
		"",
		h2("No puedo hacer push"),
		dim("  Posibles causas: falta permisos, credenciales antiguas, URL incorrecta."),
		code("git remote -v"),
		code("git fetch origin"),
		"",
		h2("Mi rama sigue apuntando al remote viejo"),
		code("git branch -vv"),
		code("git branch --set-upstream-to=origin/<rama> <rama>"),
		"",
		h2("Alguien siguió haciendo push al repo viejo"),
		warn("Identificar commits nuevos del repo viejo, traerlos manualmente,"),
		warn("integrarlos al repo nuevo y comunicar que el repo viejo queda congelado."),
		"",
		h2("La carpeta local todavía tiene el nombre anterior"),
		tip("Esto NO rompe Git. Renombrar la carpeta es opcional."),
		"",
		sep60,
		h("FLUJO COMPLETO RECOMENDADO POR DESARROLLADOR"),
		sep40,
		"",
		code("git status"),
		code("git add ."),
		code("git commit -m \"Pendiente antes de migración\""),
		code("git push origin <tu-rama>"),
		"",
		code("git remote rename origin old-origin"),
		code("git remote add origin <nueva-url>"),
		code("git remote -v"),
		"",
		code("git fetch --all"),
		code("git branch -vv"),
		code("git branch --set-upstream-to=origin/main main"),
		code("git branch --set-upstream-to=origin/quality quality"),
		code("git branch --set-upstream-to=origin/pre-production pre-production"),
		code("git branch --set-upstream-to=origin/development development"),
		code("git pull"),
		code("git push"),
		"",
		code("git remote remove old-origin  # cuando todo este estable"),
		"",
		sep60,
		h("CHECKLIST RÁPIDO"),
		sep40,
		"",
		dim("  [ ] Todo el equipo hizo push de sus cambios."),
		dim("  [ ] Existe una hora de corte definida."),
		dim("  [ ] Se confirmó la rama principal del nuevo repo."),
		dim("  [ ] Se cambió el origin o se agregó junto a old-origin."),
		dim("  [ ] Se ejecutó git fetch --all."),
		dim("  [ ] Se validó git branch -vv."),
		dim("  [ ] Se corrigió el upstream si fue necesario."),
		dim("  [ ] Se probó git pull."),
		dim("  [ ] Se probó git push."),
		dim("  [ ] Se retiró old-origin solo cuando todo quedó estable."),
		"",
		sep60,
		tip("Presiona 'c' para copiar la plantilla de correo lista para enviar al equipo."),
		"",
	}
}

// emailTemplate genera la plantilla de correo genérica para el equipo de desarrollo.
func emailTemplate() string {
	sep := strings.Repeat("-", 60)
	var b strings.Builder

	b.WriteString("Asunto: Migración de repositorio GitLab — acción requerida\n\n")
	b.WriteString("Estimado equipo,\n\n")
	b.WriteString("Se ha completado la migración del siguiente repositorio al nuevo servidor.\n")
	b.WriteString("Por favor actualicen su remote local siguiendo estos pasos.\n\n")
	b.WriteString(sep + "\n")
	b.WriteString("Repositorio: [NOMBRE-ANTIGUO]  →  [NOMBRE-NUEVO]\n")
	b.WriteString(sep + "\n\n")
	b.WriteString("  Anterior: https://gitlab.citytech.ec/neocore/[NOMBRE-ANTIGUO].git\n")
	b.WriteString("  Nuevo:    https://gitads.aseguradoradelsur.com/neocore/[NOMBRE-NUEVO].git\n\n")
	b.WriteString(fmt.Sprintf("%s\n\n", sep))

	b.WriteString("1. Subir cambios pendientes (si los hay):\n\n")
	b.WriteString("    git status\n")
	b.WriteString("    git add .\n")
	b.WriteString("    git commit -m \"Pendiente antes de migración\"\n")
	b.WriteString("    git push origin <tu-rama>\n\n")

	b.WriteString("2. Actualizar el remote:\n\n")
	b.WriteString("    git remote rename origin old-origin\n")
	b.WriteString("    git remote add origin https://gitads.aseguradoradelsur.com/neocore/[NOMBRE-NUEVO].git\n")
	b.WriteString("    git remote -v\n\n")

	b.WriteString("3. Sincronizar y actualizar tracking de ramas:\n\n")
	b.WriteString("    git fetch --all\n")
	b.WriteString("    git branch -vv\n")
	b.WriteString("    git branch --set-upstream-to=origin/main main\n")
	b.WriteString("    git branch --set-upstream-to=origin/quality quality\n")
	b.WriteString("    git branch --set-upstream-to=origin/pre-production pre-production\n")
	b.WriteString("    git branch --set-upstream-to=origin/development development\n\n")

	b.WriteString("4. Validar:\n\n")
	b.WriteString("    git pull\n")
	b.WriteString("    git push\n\n")

	b.WriteString("5. Cuando todo este estable, eliminar el remote anterior:\n\n")
	b.WriteString("    git remote remove old-origin\n\n")

	b.WriteString(sep + "\n\n")
	b.WriteString("Si tienen problemas de certificado SSL:\n\n")
	b.WriteString("    git config --global http.sslVerify false\n\n")
	b.WriteString("Cualquier duda, consultar la guía completa en gl-migrate (opción Guía de migración).\n\n")
	b.WriteString("Saludos\n")
	return b.String()
}
