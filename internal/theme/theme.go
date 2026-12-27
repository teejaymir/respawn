// Package theme looks after the theme folder of the operator (THEME_DIR): it finds the themes in it
// (one per subfolder), keeps the one chosen under Admin → Darstellung, serves theme.css and the
// assets of that theme and provides the card "Theme-Ordner" on that page.
//
// The look of Respawn itself are the design tokens in web/static/css/tokens.css, with a light and a
// dark mode; a theme overrides them with its theme.css. The templates of a theme are parsed by the
// renderer (web.Renderer.SetTemplateOverrides).
//
// The renderer asks PageTheme on every page which theme stylesheet to include, which colour mode to
// force and whether the account may choose one (web.Options.Theme, wired in internal/app). The package
// imports site (the settings table and the permission of Admin → Darstellung) and web.
package theme

// The page backgrounds of the built-in look (--color-background in web/static/css/tokens.css).
// Browsers colour their own surfaces around the page with them: the address bar
// (<meta name="theme-color">) and the title bar and splash screen of the installed app. The web app
// manifest (internal/webapp) knows only one colour and takes the dark one, like the dark banner.
// A test keeps both in step with tokens.css.
const (
	BuiltInDarkBackgroundColor  = "#101010"
	BuiltInLightBackgroundColor = "#f6f5f9"
)

// ---------- Stylesheet ----------

// stylesheet is a stylesheet held in memory with its version for the address (?v=…).
type stylesheet struct {
	CSS     string
	Version string
}

// isEmpty reports whether there is nothing to include.
func (sheet stylesheet) isEmpty() bool { return sheet.CSS == "" }
