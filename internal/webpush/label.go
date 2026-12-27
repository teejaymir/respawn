// A short name for a device, made from the User-Agent of the request that registered it, so a
// member can tell their devices apart in the list ("Chrome (Android)").

package webpush

import "strings"

// deviceLabelOf returns "Browser (System)" for a User-Agent string, or "Browser" when nothing is
// recognised. The names are the products' own and the same in every language. Only a hint for
// the list – never used for a decision.
func deviceLabelOf(userAgent string) string {
	browser := browserOf(userAgent)
	if system := systemOf(userAgent); system != "" {
		return browser + " (" + system + ")"
	}
	return browser
}

// browserOf names the browser; the order matters, because most browsers also call themselves
// Chrome and Safari.
func browserOf(userAgent string) string {
	switch {
	case strings.Contains(userAgent, "Edg/") || strings.Contains(userAgent, "EdgA/") || strings.Contains(userAgent, "EdgiOS/"):
		return "Edge"
	case strings.Contains(userAgent, "OPR/"):
		return "Opera"
	case strings.Contains(userAgent, "SamsungBrowser/"):
		return "Samsung Internet"
	case strings.Contains(userAgent, "Firefox/") || strings.Contains(userAgent, "FxiOS/"):
		return "Firefox"
	case strings.Contains(userAgent, "Chrome/") || strings.Contains(userAgent, "CriOS/"):
		return "Chrome"
	case strings.Contains(userAgent, "Safari/"):
		return "Safari"
	}
	return "Browser"
}

// systemOf names the operating system, "" when unknown. Android first: its User-Agent also says "Linux".
func systemOf(userAgent string) string {
	switch {
	case strings.Contains(userAgent, "Android"):
		return "Android"
	case strings.Contains(userAgent, "iPhone") || strings.Contains(userAgent, "iPad"):
		return "iOS"
	case strings.Contains(userAgent, "Windows"):
		return "Windows"
	case strings.Contains(userAgent, "Mac OS X") || strings.Contains(userAgent, "Macintosh"):
		return "macOS"
	case strings.Contains(userAgent, "CrOS"):
		return "ChromeOS"
	case strings.Contains(userAgent, "Linux") || strings.Contains(userAgent, "X11"):
		return "Linux"
	}
	return ""
}
