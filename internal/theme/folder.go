package theme

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"respawn/internal/auth"
	"respawn/web"
)

// ---------- Theme folder (THEME_DIR) ----------
//
// The operator can mount a folder with their own themes into the container (THEME_DIR). Every
// direct subfolder is one theme, and the folder name is the theme name:
//
//	<theme>/templates/layouts/*.html    blocks of the layout (e.g. "base", "site_header", "site_footer")
//	<theme>/templates/partials/*.html   fragments (e.g. "event_card")
//	<theme>/templates/pages/<page>.html the block "content" of one page
//	<theme>/theme.css                   own CSS, included after main.css
//	<theme>/assets/…                    fonts and images for theme.css (/theme/assets/…)
//
// Administrators choose the active theme under Admin → Darstellung (stored in site_settings as
// theme.active; empty = the built-in look). This file finds the themes, keeps the choice, serves
// theme.css and the assets of the active theme and finds out whether its theme.css supports the
// colour mode an account chooses; the templates of the theme are parsed by the renderer
// (web.Renderer.SetTemplateOverrides). The folder is opened with os.Root (internal/app), so no
// path – not even a symlink – leads out of it.

// Addresses of the active theme's files.
const (
	folderStylesheetPath = "/theme/theme.css"
	folderAssetsPath     = "/theme/assets/"
)

// maxThemeCount limits the themes offered from the folder.
const maxThemeCount = 50

// themeNamePattern is what a subfolder has to be called to count as a theme. It allows neither
// dots nor slashes, so a matching name can never be a hidden entry or lead somewhere else.
// Uppercase letters are allowed and the name stays exactly as written: it is never folded, so
// "Signal" and "signal" are two different themes.
var themeNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// Limits for the subfolders reported as skipped because of their name.
const (
	maxSkippedNameCount = 10 // more are only mentioned as "and others"
	maxSkippedNameRunes = 80 // longer names are shortened for display
)

// maxFolderStylesheetBytes limits theme.css; it is held in memory.
const maxFolderStylesheetBytes = 1 << 20

// assetContentTypes are the files /theme/assets/ delivers, by extension. No JavaScript (the
// CSP would block it anyway, but it must not even be served) and no SVG (it can carry scripts).
var assetContentTypes = map[string]string{
	".css":   "text/css; charset=utf-8",
	".woff2": "font/woff2",
	".woff":  "font/woff",
	".png":   "image/png",
	".jpg":   "image/jpeg",
	".jpeg":  "image/jpeg",
	".webp":  "image/webp",
	".avif":  "image/avif",
	".gif":   "image/gif",
	".ico":   "image/x-icon",
}

// FolderStatus describes the theme folder and the active theme's own files for Admin → Darstellung
// (the templates report the renderer, web.TemplateOverrideStatus).
type FolderStatus struct {
	HasFolder        bool     // THEME_DIR is set
	ThemeNames       []string // the themes found in the folder, sorted without regard to case
	ActiveTheme      string   // chosen under Admin → Darstellung; empty = the built-in look
	IsActiveMissing  bool     // the chosen theme is not in the folder, the built-in look is in use
	HasLegacyFiles   bool     // theme.css, templates/ or assets/ lie directly in THEME_DIR and are ignored
	IsTruncated      bool     // more than maxThemeCount themes, the rest is ignored
	ScanError        string   // why THEME_DIR could not be read
	HasStylesheet    bool     // the active theme's theme.css exists and is included
	StylesheetError  string   // why theme.css is not included (too large, unreadable)
	StylesheetLength int      // size of theme.css in bytes
	HasColorModes    bool     // theme.css has rules for a forced light and a forced dark mode
	// SkippedNames are subfolders that are no theme because of their name, shortened for display
	SkippedNames        []string
	HasMoreSkippedNames bool // more than maxSkippedNameCount subfolders were skipped
}

// ---------- Finding themes ----------

// folderScan is what a look into THEME_DIR found.
type folderScan struct {
	themeNames          []string // sorted without regard to case, at most maxThemeCount
	skippedNames        []string // subfolders with an invalid name, for display only, at most maxSkippedNameCount
	hasMoreSkippedNames bool     // more than maxSkippedNameCount subfolders with an invalid name
	hasLegacyFiles      bool     // parts of a theme lie directly in THEME_DIR
	isTruncated         bool     // more than maxThemeCount themes
	errorText           string   // why THEME_DIR could not be read
}

// isReservedName reports whether a name belongs to a part of a theme: "templates" and "assets" in
// any spelling. Directly in THEME_DIR they are leftovers of the former layout (the folder itself
// was the theme), and "Templates" is most likely meant that way too.
func isReservedName(name string) bool {
	return strings.EqualFold(name, "templates") || strings.EqualFold(name, "assets")
}

// isThemeName reports whether a subfolder with this name counts as a theme.
func isThemeName(name string) bool {
	return themeNamePattern.MatchString(name) && !isReservedName(name)
}

// formatSkippedName prepares the name of a skipped subfolder for display. The name comes from the
// file system and follows no rule, so it is made valid UTF-8 and shortened. The result is never
// used as a path.
func formatSkippedName(name string) string {
	displayName := strings.ToValidUTF8(name, "\uFFFD")
	if shortened := web.TruncateRunes(displayName, maxSkippedNameRunes); shortened != displayName {
		return shortened + "…"
	}
	return displayName
}

// scanThemes looks for themes in THEME_DIR: the direct subfolders with a valid name. Other
// subfolders are remembered as skipped, so the administrator learns why a theme is missing; files,
// hidden entries and "templates"/"assets" are not reported there. A nil folder (no THEME_DIR) has
// nothing.
func scanThemes(folder fs.FS) folderScan {
	var scan folderScan
	if folder == nil {
		return scan
	}
	entries, err := fs.ReadDir(folder, ".")
	if err != nil {
		scan.errorText = err.Error()
		return scan
	}
	// fs.ReadDir sorts by bytes, which puts all uppercase names first. Sorting has to happen before
	// the loop, because the limits below cut off whatever comes last. The sort is stable, so names
	// differing only in case ("Signal", "signal") keep their byte order.
	slices.SortStableFunc(entries, func(first, second fs.DirEntry) int {
		return strings.Compare(strings.ToLower(first.Name()), strings.ToLower(second.Name()))
	})
	for _, entry := range entries {
		name := entry.Name()
		if name == "theme.css" || isReservedName(name) {
			scan.hasLegacyFiles = true
			continue
		}
		if strings.HasPrefix(name, ".") {
			continue
		}
		// Stat instead of the entry's type: a symlink to another folder inside THEME_DIR counts,
		// one that leads out of it is refused by os.Root
		if info, err := fs.Stat(folder, name); err != nil || !info.IsDir() {
			continue
		}
		switch {
		case !isThemeName(name):
			if len(scan.skippedNames) == maxSkippedNameCount {
				scan.hasMoreSkippedNames = true
				continue
			}
			scan.skippedNames = append(scan.skippedNames, formatSkippedName(name))
		case len(scan.themeNames) == maxThemeCount:
			scan.isTruncated = true
		default:
			scan.themeNames = append(scan.themeNames, name)
		}
	}
	return scan
}

// openTheme returns the folder of the named theme if the scan found it, otherwise nil. Only names
// the scan found become a path – neither a form value nor a stored one is trusted as such.
func openTheme(folder fs.FS, scan folderScan, themeName string) fs.FS {
	if !slices.Contains(scan.themeNames, themeName) {
		return nil
	}
	themeFolder, err := fs.Sub(folder, themeName)
	if err != nil {
		return nil
	}
	return themeFolder
}

// ---------- Choosing the theme ----------

// ErrUnknownTheme: the chosen name is not one of the themes in THEME_DIR.
var ErrUnknownTheme = errors.New("theme not found in the theme folder")

// ReloadFolder looks into THEME_DIR again (Admin → Darstellung → Neu laden): new themes appear and
// theme.css of the chosen theme is read again. A chosen theme that is not (or no longer) there
// leaves the built-in look in use until it is back or someone chooses another one.
func (s *Service) ReloadFolder() FolderStatus {
	s.applyTheme(scanThemes(s.folder), s.FolderStatus().ActiveTheme)
	return s.FolderStatus()
}

// ChooseTheme looks into THEME_DIR again, stores the chosen theme (empty = the built-in look) and
// takes it into use. A name that this fresh look did not find is refused with ErrUnknownTheme and
// nothing changes.
func (s *Service) ChooseTheme(ctx context.Context, themeName string) error {
	scan := scanThemes(s.folder)
	if themeName != "" && !slices.Contains(scan.themeNames, themeName) {
		return ErrUnknownTheme
	}
	if err := s.store.SaveActiveTheme(ctx, themeName); err != nil {
		return fmt.Errorf("storing active theme: %w", err)
	}
	s.applyTheme(scan, themeName)
	return nil
}

// applyTheme takes a scan and the chosen theme into use: it opens the theme's folder, reads its
// theme.css and checks it for the colour modes. A missing theme.css is no error; a too large or
// unreadable one is reported in FolderStatus and left out.
func (s *Service) applyTheme(scan folderScan, themeName string) {
	activeFolder := openTheme(s.folder, scan, themeName)
	sheet, stylesheetError := readFolderStylesheet(activeFolder)
	hasColorModes := hasColorModeSelectors(sheet.CSS)

	s.mutex.Lock()
	s.scan, s.activeTheme, s.activeFolder = scan, themeName, activeFolder
	s.folderSheet, s.folderStylesheetError, s.folderHasColorModes = sheet, stylesheetError, hasColorModes
	s.mutex.Unlock()

	if scan.errorText != "" {
		s.log.Error("theme folder not readable", "err", scan.errorText)
	}
	if scan.isTruncated {
		s.log.Warn("too many themes in the theme folder, the rest is ignored", "max", maxThemeCount)
	}
	if len(scan.skippedNames) > 0 {
		s.log.Warn("theme folder subfolders with invalid names skipped", "names", scan.skippedNames,
			"hasMore", scan.hasMoreSkippedNames)
	}
	if themeName != "" && activeFolder == nil {
		s.log.Warn("chosen theme not found, using the built-in look", "theme", themeName)
	}
	if stylesheetError != "" {
		s.log.Error("theme.css not loaded", "theme", themeName, "err", stylesheetError)
	}
}

// ActiveTemplates returns templates/ of the active theme for the renderer; nil = built-in
// templates. A theme without that folder simply has none.
func (s *Service) ActiveTemplates() fs.FS {
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	if s.activeFolder == nil {
		return nil
	}
	templates, err := fs.Sub(s.activeFolder, "templates")
	if err != nil {
		return nil
	}
	return templates
}

// ---------- theme.css ----------

// readFolderStylesheet reads theme.css of a theme's folder; an empty sheet without folder or file.
func readFolderStylesheet(folder fs.FS) (stylesheet, string) {
	if folder == nil {
		return stylesheet{}, ""
	}
	file, err := folder.Open("theme.css")
	if errors.Is(err, fs.ErrNotExist) {
		return stylesheet{}, ""
	}
	if err != nil {
		return stylesheet{}, err.Error()
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, maxFolderStylesheetBytes+1))
	if err != nil {
		return stylesheet{}, err.Error()
	}
	if len(content) > maxFolderStylesheetBytes {
		return stylesheet{}, fmt.Sprintf("theme.css is larger than %d bytes", maxFolderStylesheetBytes)
	}
	if len(content) == 0 {
		return stylesheet{}, ""
	}
	digest := sha256.Sum256(content)
	return stylesheet{CSS: string(content), Version: hex.EncodeToString(digest[:8])}, ""
}

// ---------- Colour modes ----------

// cssCommentPattern matches a CSS comment.
var cssCommentPattern = regexp.MustCompile(`(?s)/\*.*?\*/`)

// colorModeSelectorPattern matches an attribute selector for a forced colour mode, such as
// [data-color-mode="dark"] in :root[data-color-mode="dark"] or :root:not([data-color-mode="light"]).
// The first group is the mode.
var colorModeSelectorPattern = regexp.MustCompile(`\[\s*data-color-mode\s*=\s*["']?(light|dark)["']?\s*\]`)

// hasColorModeSelectors reports whether theme.css is written for the colour mode an account chooses
// (Mein Konto -> Farbschema): it needs selectors for both values of the attribute data-color-mode,
// which the block html_start puts on <html>. prefers-color-scheme alone is not enough – such a theme
// follows the system but cannot be forced. Comments are ignored, so a file that only explains the
// rule does not count. Only theme.css is read, not stylesheets it imports.
func hasColorModeSelectors(css string) bool {
	foundModes := map[string]bool{}
	for _, match := range colorModeSelectorPattern.FindAllStringSubmatch(cssCommentPattern.ReplaceAllString(css, ""), -1) {
		foundModes[match[1]] = true
	}
	return foundModes[auth.ColorModeLight] && foundModes[auth.ColorModeDark]
}

// ---------- State ----------

// FolderStatus returns the state of the theme folder and the active theme's own files.
func (s *Service) FolderStatus() FolderStatus {
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	return FolderStatus{HasFolder: s.folder != nil, ThemeNames: slices.Clone(s.scan.themeNames),
		ActiveTheme: s.activeTheme, IsActiveMissing: s.activeTheme != "" && s.activeFolder == nil,
		HasLegacyFiles: s.scan.hasLegacyFiles, IsTruncated: s.scan.isTruncated, ScanError: s.scan.errorText,
		HasStylesheet: !s.folderSheet.isEmpty(), StylesheetError: s.folderStylesheetError,
		StylesheetLength: len(s.folderSheet.CSS), HasColorModes: s.folderHasColorModes,
		SkippedNames: slices.Clone(s.scan.skippedNames), HasMoreSkippedNames: s.scan.hasMoreSkippedNames}
}

// activeStylesheet returns theme.css of the active theme; empty without one.
func (s *Service) activeStylesheet() stylesheet {
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	return s.folderSheet
}

// ---------- Assets ----------

// themeAsset is an opened file below assets/ of the active theme.
type themeAsset struct {
	file        fs.File
	info        fs.FileInfo
	contentType string
	entityTag   string // value of the ETag header, see assetEntityTag
}

// openAsset opens a file below assets/ of the active theme for delivery. Only known types, valid
// paths without hidden parts ("." at the start of a segment) and regular files; everything
// else counts as not found. os.Root behind the folder keeps "..", absolute paths and
// symlinks that lead out of THEME_DIR away on top.
func (s *Service) openAsset(assetPath string) (themeAsset, error) {
	s.mutex.RLock()
	themeName, activeFolder := s.activeTheme, s.activeFolder
	s.mutex.RUnlock()

	contentType, isAllowed := assetContentTypes[strings.ToLower(path.Ext(assetPath))]
	if activeFolder == nil || !isAllowed || !fs.ValidPath(assetPath) || hasHiddenSegment(assetPath) {
		return themeAsset{}, fs.ErrNotExist
	}
	file, err := activeFolder.Open("assets/" + assetPath)
	if err != nil {
		return themeAsset{}, fs.ErrNotExist
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		return themeAsset{}, fs.ErrNotExist
	}
	return themeAsset{file: file, info: info, contentType: contentType, entityTag: assetEntityTag(themeName, info)}, nil
}

// assetEntityTag identifies the version of an asset: theme, size and time of the last change.
// The address of an asset is the same in every theme, and the date alone would not do: after a
// switch the file of the new theme may well be older than the one the browser holds.
func assetEntityTag(themeName string, info fs.FileInfo) string {
	digest := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%d", themeName, info.Size(), info.ModTime().UnixNano())))
	return `"` + hex.EncodeToString(digest[:8]) + `"`
}

// hasHiddenSegment reports whether a path has a part starting with "." (.git, .env …).
func hasHiddenSegment(assetPath string) bool {
	for _, segment := range strings.Split(assetPath, "/") {
		if strings.HasPrefix(segment, ".") {
			return true
		}
	}
	return false
}

// ---------- Handlers ----------

// serveFolderStylesheet (GET /theme/theme.css, public) delivers theme.css of the active theme,
// held in memory since start, the last choice or "Neu laden". The address carries the version (?v=),
// so the browser may keep it for a year; without an active theme or theme.css: 404.
func (h *Handler) serveFolderStylesheet(w http.ResponseWriter, r *http.Request) {
	sheet := h.service.activeStylesheet()
	if sheet.isEmpty() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	_, _ = w.Write([]byte(sheet.CSS))
}

// serveFolderAsset (GET /theme/assets/{path...}, public) delivers a font or image of the active
// theme (assetContentTypes). The browser revalidates on every use (ETag), so a changed file or
// another theme shows without a new address. Unknown, hidden or forbidden files: 404.
func (h *Handler) serveFolderAsset(w http.ResponseWriter, r *http.Request) {
	asset, err := h.service.openAsset(r.PathValue("path"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer asset.file.Close()
	readSeeker, isSeekable := asset.file.(io.ReadSeeker)
	if !isSeekable {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", asset.contentType)
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", asset.entityTag)
	// No modification time: ServeContent then sends no Last-Modified and ignores If-Modified-Since,
	// which a copy of another theme's file could answer wrongly with 304
	http.ServeContent(w, r, asset.info.Name(), time.Time{}, readSeeker)
}
