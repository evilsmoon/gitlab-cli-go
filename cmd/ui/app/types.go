package app

// Screen identifies which screen is currently active.
type Screen int

const (
	ScreenMenu Screen = iota
	ScreenConfig
	ScreenMigration
	ScreenRepos
	ScreenCIVars
	ScreenMigrateVars
	ScreenCleanup
)

// MenuAction mirrors the integer values returned by menu.ActionMsg.Action.
const (
	ActionMigrateRepos = iota
	ActionManageRepos
	ActionCIVars
	ActionMigrateVars
	ActionCleanup      // nuevo: limpiar/renombrar repos
	ActionConfig       // reconfigurar credenciales
	ActionQuit
)
