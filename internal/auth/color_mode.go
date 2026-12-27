package auth

import (
	"errors"
)

// ---------- Colour mode of an account ----------
//
// Every account chooses how the site looks for it (Mein Konto -> Farbschema). The value is a
// preference, not a credential, so neither credentials nor Keycloak or Discord are involved. It has
// no effect only while a theme folder's theme.css without both modes is active (package
// internal/theme).

// The colour modes an account can choose (column users.color_mode).
const (
	// ColorModeSystem follows the operating system or browser (prefers-color-scheme); the default.
	ColorModeSystem = "system"
	// ColorModeLight shows the light mode whatever the system asks for.
	ColorModeLight = "light"
	// ColorModeDark shows the dark mode whatever the system asks for.
	ColorModeDark = "dark"
)

// ErrUnknownColorMode is returned for a value that is none of the ColorMode constants.
var ErrUnknownColorMode = errors.New("unknown colour mode")

// IsKnownColorMode reports whether the value is one of the ColorMode constants. Input from a form
// is checked with it before it is stored.
func IsKnownColorMode(colorMode string) bool {
	switch colorMode {
	case ColorModeSystem, ColorModeLight, ColorModeDark:
		return true
	}
	return false
}
