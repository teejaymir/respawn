// Functions the templates can call ({{formatDate .StartsAt}}, {{siteTitle}} …): general ones for every
// template and those the layout reads the settings of the site with.

package web

import (
	"html/template"
	"maps"
	"strings"
	"time"
)

// newTemplateFunctions returns the helper functions available in all templates, also in those of a theme.
func newTemplateFunctions(options Options) template.FuncMap {
	templateFunctions := newGeneralFunctions(options)
	maps.Copy(templateFunctions, newLayoutFunctions(options))
	return templateFunctions
}

// newGeneralFunctions returns the functions that format values and build parts of a page.
func newGeneralFunctions(options Options) template.FuncMap {
	location := options.Location
	return template.FuncMap{
		"formatDate": func(moment time.Time) string { return FormatDateTime(moment, location) },
		// formatTimeWithSeconds for comparing two clocks, e.g. "18:00:24 Uhr"
		"formatTimeWithSeconds": func(moment time.Time) string { return FormatTimeWithSeconds(moment, location) },
		"isoDate":               func(moment time.Time) string { return moment.Format(time.RFC3339) },
		// formatDay for pure date specifications (DATE columns): without conversion into the
		// time zone, otherwise midnight UTC would become the previous day.
		"formatDay": FormatDate,
		// staticURL for the files below web/static, with their version
		// ({{staticURL "css/main.css"}} → /static/css/main.css?v=…): the browser keeps such an
		// address for a year, see Static
		"staticURL": StaticURL,
		// numberSeparators for example numbers in hints ({{(numberSeparators).Decimal}})
		"numberSeparators": CurrentSeparators,
		// formatPeriod for periods (events), e.g. "Fr., 13.11.2026, 18:00 Uhr – So., 15.11.2026, 14:00 Uhr"
		"formatPeriod": func(start, end time.Time) string { return formatPeriod(start.In(location), end.In(location)) },
		// formatEuro for amounts in cents (entry fee), e.g. "25,00 €"
		"formatEuro": FormatEuroCents,
		// paginationInto lets the shared fragment "pagination" load pages via HTMX
		// ({{template "pagination" (paginationInto .Pagination "#news-results")}})
		"paginationInto": paginationInto,
		// maxUploadMegabytes and maxUploadBytes show the upload limit of the media library
		// ("max. {{maxUploadMegabytes}} MB", data-max-upload-bytes for the editor's JavaScript)
		"maxUploadMegabytes": func() int { return MaxUploadMegabytes },
		"maxUploadBytes":     func() int { return MaxUploadBytes },
		// add for counts from 1 in loops ({{add $index 1}})
		"add": func(first, second int) int { return first + second },
		// email places an allowed break point (<wbr>) before the @: long addresses
		// may wrap in narrow table columns instead of widening them.
		"email": func(address string) template.HTML {
			localPart, domain, hasAt := strings.Cut(address, "@")
			if !hasAt {
				return template.HTML(template.HTMLEscapeString(address))
			}
			return template.HTML(template.HTMLEscapeString(localPart) + "<wbr>@" + template.HTMLEscapeString(domain))
		},
		// dump writes everything a template can reach from a value ({{dump .}}); only with
		// IsDataDumpEnabled, so that a forgotten dump in a template shows nothing in production
		"dump": func(value any) string {
			if !options.IsDataDumpEnabled {
				return ""
			}
			return dumpTemplateData(value)
		},
	}
}

// newLayoutFunctions returns the functions for what the layout shows on every page: title, icons, banner,
// links to articles and to the registration, footer. A setting that is missing in options gets a default.
func newLayoutFunctions(options Options) template.FuncMap {
	location := options.Location
	return template.FuncMap{
		"year":               func() int { return time.Now().In(location).Year() },
		"isRegistrationOpen": func() bool { return options.IsRegistrationOpen },
		// siteTitle and titleParts return the page title for the layout
		"siteTitle":  func() string { return siteTitle(options) },
		"titleParts": func() TitleParts { return splitTitle(siteTitle(options)) },
		// faviconURL and faviconPNGURL return the addresses for <link rel="icon">
		"faviconURL": func() string {
			if options.FaviconURL == nil {
				return "/static/favicon.svg"
			}
			return options.FaviconURL()
		},
		"faviconPNGURL": func() string {
			if options.FaviconPNGURL == nil {
				return "/static/favicon.png"
			}
			return options.FaviconPNGURL()
		},
		// articleLinks returns the linked articles for menu and footer
		"articleLinks": func() ArticleLinks {
			if options.ArticleLinks == nil {
				return ArticleLinks{}
			}
			return options.ArticleLinks()
		},
		// sourceLink returns the link to the source code for the footer
		"sourceLink": func() Link {
			if options.SourceLink == nil {
				return Link{}
			}
			return options.SourceLink()
		},
		// banner returns the current banner for the layout
		"banner": func() Banner {
			if options.Banner == nil {
				return Banner{}
			}
			return options.Banner()
		},
	}
}

// ---------- Page title ----------

// siteTitle returns the page title or – without a setting – a default.
func siteTitle(options Options) string {
	if options.SiteTitle == nil {
		return "Respawn"
	}
	return options.SiteTitle()
}

// TitleParts is the page title split for the banner placeholder: Main
// (before the first hyphen, blue) and Rest (from the hyphen on, red).
type TitleParts struct {
	Main string
	Rest string
}

// splitTitle splits the title at the first hyphen; without a hyphen Rest is empty.
func splitTitle(title string) TitleParts {
	if hyphenIndex := strings.Index(title, "-"); hyphenIndex > 0 {
		return TitleParts{Main: title[:hyphenIndex], Rest: title[hyphenIndex:]}
	}
	return TitleParts{Main: title}
}
