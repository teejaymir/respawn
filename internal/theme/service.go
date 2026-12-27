package theme

import (
	"context"
	"io/fs"
	"log/slog"
	"sync"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/auth"
	"respawn/web"
)

// Service holds the state of the theme folder in memory (read on every page) and stores the chosen
// theme in site_settings.
type Service struct {
	store  *Store
	log    *slog.Logger
	folder fs.FS // THEME_DIR opened with os.Root; nil = none

	mutex sync.RWMutex
	// Theme folder (folder.go): what the last look into THEME_DIR found, the chosen theme, its
	// folder, theme.css and whether that supports both colour modes
	scan                  folderScan
	activeTheme           string // theme.active; empty = the built-in look
	activeFolder          fs.FS  // folder of the active theme; nil = built-in look or theme not found
	folderSheet           stylesheet
	folderStylesheetError string
	folderHasColorModes   bool
}

// Load reads the chosen theme and looks into the theme folder at startup; folder is nil without
// THEME_DIR.
func Load(ctx context.Context, db *pgxpool.Pool, log *slog.Logger, folder fs.FS) (*Service, error) {
	service := &Service{store: NewStore(db), log: log, folder: folder}
	storedName, err := service.store.LoadActiveTheme(ctx)
	if err != nil {
		return nil, err
	}
	service.applyTheme(scanThemes(folder), storedName)
	return service, nil
}

// ---------- Theme of the pages ----------

// PageTheme returns the theme of a page (web.Options.Theme): theme.css of the active theme (no
// address while there is nothing to include), the colour mode and the colours of the browser's
// surfaces.
//
// The built-in look has a light and a dark mode: the page follows the system unless the logged-in
// account chose one. A theme.css with rules for both modes works the same way. One without them was
// written on top of the dark look, so under it the page stays dark and nothing can be chosen.
func (s *Service) PageTheme(viewer *web.Viewer) web.PageTheme {
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	pageTheme := web.PageTheme{FolderStylesheetURL: stylesheetURL(folderStylesheetPath, s.folderSheet)}
	if pageTheme.FolderStylesheetURL != "" && !s.folderHasColorModes {
		pageTheme.ColorMode = auth.ColorModeDark
	} else {
		pageTheme.HasColorModes = true
		pageTheme.ColorMode = forcedColorMode(viewer)
	}
	pageTheme.BrowserColors = browserColors(pageTheme.ColorMode)
	return pageTheme
}

// forcedColorMode returns the mode a page has to force for the viewer: light or dark, or nothing for
// "system" and for visitors without login. Only the two constants come back, so no stored text ever
// reaches the attribute.
func forcedColorMode(viewer *web.Viewer) string {
	if viewer == nil {
		return ""
	}
	switch viewer.ColorMode {
	case auth.ColorModeLight:
		return auth.ColorModeLight
	case auth.ColorModeDark:
		return auth.ColorModeDark
	}
	return ""
}

// browserColors returns the <meta name="theme-color"> of a page: the background of the forced mode,
// or one colour per mode while the page follows the system. They are those of the built-in look; a
// theme cannot name its own.
func browserColors(forcedMode string) []web.BrowserColor {
	switch forcedMode {
	case auth.ColorModeLight:
		return []web.BrowserColor{{Color: BuiltInLightBackgroundColor}}
	case auth.ColorModeDark:
		return []web.BrowserColor{{Color: BuiltInDarkBackgroundColor}}
	}
	return []web.BrowserColor{
		{Media: "(prefers-color-scheme: light)", Color: BuiltInLightBackgroundColor},
		{Media: "(prefers-color-scheme: dark)", Color: BuiltInDarkBackgroundColor},
	}
}

// stylesheetURL returns the address of a stylesheet with its version; empty without content.
func stylesheetURL(path string, sheet stylesheet) string {
	if sheet.isEmpty() {
		return ""
	}
	return path + "?v=" + sheet.Version
}
