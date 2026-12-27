// Tests for the mail layout of a theme (theme_layout.go): what a theme may change, which files
// are refused because mails must never load anything or leak the links they carry, and the way
// back to the built-in layout when a theme fails while rendering.

package mail

import (
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"respawn/internal/markdown"
)

// themeFrame is the smallest frame a theme may write; extra goes in front of the content.
func themeFrame(extra string) string {
	return `{{define "mail_layout"}}<html><body>THEMED ` + extra + ` {{.Content}} {{template "mail_footer_notice" .}}</body></html>{{end}}`
}

// themeSource is the templates folder of a theme with the given mail layout.
func themeSource(layout string) fstest.MapFS {
	return fstest.MapFS{"mail/layout.html": {Data: []byte(layout)}}
}

// newThemedService is a mail service as far as composing needs it, with the site title.
func newThemedService(siteTitle string) *Service {
	return &Service{now: time.Now, log: slog.New(slog.NewTextHandler(io.Discard, nil)), site: Site{
		Title:     func() string { return siteTitle },
		PublicURL: func() string { return "https://lan.example.org" },
	}}
}

// composeHTML returns the HTML part of the mail name composed by the service.
func composeHTML(t *testing.T, service *Service, name string) string {
	t.Helper()
	message, err := service.Compose("gast@example.org", name, sampleMailData())
	if err != nil {
		t.Fatalf("composing %s: %v", name, err)
	}
	return message.HTML
}

// TestThemeColorsChangeLayoutAndContent: redefining colour blocks restyles the frame, the
// content and the dark mode; the text part and the built-in way back stay as they were.
func TestThemeColorsChangeLayoutAndContent(t *testing.T) {
	service := newThemedService("Respawn")
	builtIn, err := service.Compose("gast@example.org", "password_reset", sampleMailData())
	if err != nil {
		t.Fatal(err)
	}

	status := service.SetTemplateOverrides(themeSource(`{{define "mail_color_accent"}}#ff4d00{{end}}
		{{define "mail_color_dark_accent"}} #AB12CD {{end}}`))
	if !status.IsConfigured || !status.IsLoaded || status.LoadError != "" ||
		strings.Join(status.OverriddenBlocks, ",") != "mail_color_accent,mail_color_dark_accent" {
		t.Fatalf("status = %+v", status)
	}
	themed, err := service.Compose("gast@example.org", "password_reset", sampleMailData())
	if err != nil {
		t.Fatal(err)
	}
	for _, wanted := range []string{
		"border-top:4px solid #ff4d00;",                         // frame
		"padding:10px 18px;background-color:#ff4d00;",           // button in the content
		".mail-button { background-color:  #AB12CD  !important", // dark mode
		"https://lan.example.org/account/reset-password?token=sample",
	} {
		if !strings.Contains(themed.HTML, wanted) {
			t.Errorf("themed mail lacks %q:\n%s", wanted, themed.HTML)
		}
	}
	if themed.Text != builtIn.Text || themed.Subject != builtIn.Subject {
		t.Error("the theme changed the text part or the subject")
	}

	if status := service.SetTemplateOverrides(nil); status.IsConfigured || status.IsLoaded {
		t.Errorf("status without theme = %+v", status)
	}
	if got := composeHTML(t, service, "password_reset"); got != builtIn.HTML {
		t.Error("the built-in layout is not back")
	}
}

// TestThemeRendersEveryMail: an own frame, style blocks and helper blocks work with all mails,
// also with images in the Markdown of circular mails and settings that contain forbidden words –
// none of that is the theme's doing, so nothing falls back.
func TestThemeRendersEveryMail(t *testing.T) {
	service := newThemedService("Img url( src= Party")
	layout := themeFrame(`{{template "theme_greeting" .}}<a title="{{.SiteTitle}}" href="https://example.org/">Web</a>`) +
		`{{define "theme_greeting"}}<p style="{{template "mail_style_muted"}}">Hallo von {{.SiteTitle}}</p>{{end}}` +
		`{{define "mail_style_button"}}display:inline-block;font-family:'Segoe UI',sans-serif;background-color:{{template "mail_color_accent"}};{{end}}`
	if status := service.SetTemplateOverrides(themeSource(layout)); !status.IsLoaded {
		t.Fatalf("theme rejected: %s", status.LoadError)
	}
	names, err := mailNames()
	if err != nil {
		t.Fatal(err)
	}
	data := sampleMailData()
	data["BodyHTML"] = markdown.RenderMail("![Plan](/media/plan.png)\n\n[Karte](https://example.org/?src=1)", "https://lan.example.org")
	for _, name := range names {
		message, err := service.Compose("gast@example.org", name, data)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !strings.Contains(message.HTML, "THEMED") || strings.Contains(message.HTML, "respawn-mail-content") ||
			strings.Contains(message.HTML, "ZgotmplZ") || !strings.Contains(message.HTML, "Mein Konto → Benachrichtigungen") {
			t.Errorf("%s: unexpected themed mail:\n%s", name, message.HTML)
		}
	}
	if status := service.TemplateOverrideStatus(); status.FallbackCount != 0 {
		t.Errorf("fallbacks: %+v", status)
	}
}

// TestThemeMayCopyTheBuiltInLayout: the built-in file passes the rules for themes (without the
// protected footer notice), so a theme can start from a copy of it.
func TestThemeMayCopyTheBuiltInLayout(t *testing.T) {
	builtIn := readTemplate(t, htmlLayoutFile)
	copied, _, found := strings.Cut(builtIn, `{{define "mail_footer_notice"`)
	if !found {
		t.Fatal("footer notice not found")
	}
	if status := newThemedService("Respawn").SetTemplateOverrides(themeSource(copied)); !status.IsLoaded {
		t.Errorf("copy rejected: %s", status.LoadError)
	}
}

// TestThemeMailLayoutAbsent: a theme without templates/mail changes nothing and is no error.
func TestThemeMailLayoutAbsent(t *testing.T) {
	for name, source := range map[string]fstest.MapFS{
		"no mail folder": {"layouts/theme.html": {Data: []byte(`x`)}},
		"empty theme":    {},
	} {
		status := newThemedService("Respawn").SetTemplateOverrides(source)
		if status.IsConfigured || status.IsLoaded || status.LoadError != "" {
			t.Errorf("%s: status = %+v", name, status)
		}
	}
}

// TestThemeMailLayoutRejected: every theme that could make a mail client load something, add
// forms, reach the data of a mail or lose content or footer notice is not used at all.
func TestThemeMailLayoutRejected(t *testing.T) {
	frame := func(extra string) fstest.MapFS { return themeSource(themeFrame(extra)) }
	ownFrame := func(body string) fstest.MapFS {
		return themeSource(`{{define "mail_layout"}}THEMED ` + body + `{{end}}`)
	}
	block := func(definition string) fstest.MapFS { return themeSource(themeFrame("") + definition) }
	const notice = `{{template "mail_footer_notice" .}}`

	testCases := map[string]fstest.MapFS{
		// External resources
		"image":               frame(`<img src="https://evil.example/p.png">`),
		"image upper case":    frame(`<IMG SRC="https://evil.example/p.png">`),
		"image alias":         frame(`<image href="x">`),
		"picture":             frame(`<picture></picture>`),
		"video":               frame(`<video></video>`),
		"audio":               frame(`<audio></audio>`),
		"source":              frame(`<source>`),
		"svg":                 frame(`<svg></svg>`),
		"linked style sheet":  frame(`<link rel="stylesheet" href="https://evil.example/a.css">`),
		"meta refresh":        frame(`<meta content="0;https://evil.example/" HTTP-EQUIV="refresh">`),
		"src with space":      frame(`<div src = "x">`),
		"src with newline":    frame("<div src\n=\"x\">"),
		"srcset":              frame(`<div srcset="x">`),
		"background":          frame(`<table background="https://evil.example/p.png">`),
		"poster":              frame(`<div poster="x">`),
		"ping":                frame(`<a href="https://example.org/" ping="https://evil.example/">x</a>`),
		"css url":             block(`{{define "mail_style_card"}}background-image:url(https://evil.example/p.png);{{end}}`),
		"css url upper case":  frame(`<div style="background:URL (x)">`),
		"css url split":       frame(`<div style="background:u{{""}}rl(x)">`),
		"css url by comment":  frame(`<div style="background:u{{/* hidden */}}rl(x)">`),
		"css url entity":      frame(`<div style="background:&#117;rl(x)">`),
		"css url escape":      frame(`<div style="background:u\72l(x)">`),
		"css url entity sign": frame(`<div style="background:u&bsol;72l(x)">`),
		"css url by branch":   frame(`<div style="background:u{{if false}}x{{end}}rl(x)">`),
		"css url by blocks":   block(`{{define "theme_rl"}}rl({{end}}{{define "mail_style_link"}}background:u{{template "theme_rl"}}x);{{end}}`),
		"attribute by branch": frame(`<div s{{if false}}x{{end}}rc="x">`),
		"image-set":           frame(`<style>a { background: -webkit-image-set("x" 1x) }</style>`),
		"import":              frame(`<style>@IMPORT "https://evil.example/a.css";</style>`),
		"font-face":           frame(`<style>@font-face { font-family: x }</style>`),
		"unused helper":       block(`{{define "theme_unused"}}<img>{{end}}`),
		"text outside blocks": block(`<img src="x">`),
		// Names and attributes from actions
		"tag from an action":       frame(`<{{"img"}} alt="">`),
		"tag split by an action":   frame(`<im{{""}}g alt="">`),
		"tag split by a block":     block(`{{define "theme_g"}}g{{end}}{{define "theme_x"}}<im{{template "theme_g"}}{{end}}`),
		"attribute from an action": frame(`<table back{{"ground"}}="x">`),
		"style leaves attribute":   block(`{{define "mail_style_link"}}color:red" title="x{{end}}`),
		"called block leaves attribute": block(`{{define "theme_end"}}" title="x{{end}}` +
			`{{define "mail_style_button"}}color:red;{{template "theme_end"}}{{end}}`),
		"attribute name after leaving": block(`{{define "mail_style_button"}}" data-{{"x"}}="1{{end}}`),
		"style element left": themeSource(themeFrame(`<style>a { {{template "mail_style_quote"}} }</style>`) +
			`{{define "mail_style_quote"}}}</style><p>{{end}}`),
		// Forms and scripts
		"form":   frame(`<form action="https://evil.example/">`),
		"script": frame(`<script>x()</script>`),
		"button": frame(`<button>x</button>`),
		// Colour blocks
		"colour block with url":   block(`{{define "mail_color_accent"}}url(x){{end}}`),
		"colour block with css":   block(`{{define "mail_color_accent"}}#ff4d00;display:none{{end}}`),
		"colour block short":      block(`{{define "mail_color_accent"}}#fff{{end}}`),
		"colour block named":      block(`{{define "mail_color_accent"}}orange{{end}}`),
		"colour block action":     block(`{{define "mail_color_accent"}}{{"#ff4d00"}}{{end}}`),
		"colour block empty":      block(`{{define "mail_color_accent"}}{{end}}`),
		"new colour block no hex": block(`{{define "mail_color_theme"}}red{{end}}`),
		// The frame
		"without content":        ownFrame(notice),
		"without footer notice":  ownFrame(`{{.Content}}`),
		"content only in a link": ownFrame(`<a href="https://evil.example/?c={{.Content}}">x</a>` + notice),
		"content in a comment":   ownFrame(`<!-- {{.Content}} -->` + notice),
		"content not taken":      ownFrame(`{{if false}}{{.Content}}{{end}}` + notice),
		"notice in a comment":    ownFrame(`{{.Content}}<!-- ` + notice + ` -->`),
		"notice not taken":       ownFrame(`{{.Content}}{{if false}}` + notice + `{{end}}`),
		"notice in an attribute": ownFrame(`{{.Content}}<div title="` + notice + `">`),
		"notice without data":    ownFrame(`{{.Content}}{{template "mail_footer_notice"}}`),
		"frame reads mail data":  ownFrame(`{{.Data}}{{.Content}}` + notice),
		"empty frame":            themeSource(`{{define "mail_layout"}}{{end}}`),
		// Blocks a theme must not touch
		"footer notice replaced":   block(`{{define "mail_footer_notice"}}x{{end}}`),
		"footer notice as block":   block(`{{define "theme_x"}}{{block "mail_footer_notice" .}}x{{end}}{{end}}`),
		"content replaced":         block(`{{define "content"}}x{{end}}`),
		"subject replaced":         block(`{{define "subject"}}x{{end}}`),
		"text layout replaced":     block(`{{define "mail_layout_text"}}x{{end}}`),
		"block of a mail replaced": block(`{{define "circular_reason"}}{{.Name}}{{end}}`),
		"content called":           frame(`{{template "content" .}}`),
		// Files
		"other mail file":  {"mail/layout.html": {Data: []byte(themeFrame(""))}, "mail/password_reset.html": {Data: []byte(`x`)}},
		"only other file":  {"mail/layout.txt": {Data: []byte(`x`)}},
		"folder":           {"mail/partials/x.html": {Data: []byte(`x`)}},
		"layout is folder": {"mail/layout.html/x.html": {Data: []byte(`x`)}},
		"too large":        themeSource(themeFrame(strings.Repeat("x", maxThemeLayoutBytes))),
		// Broken files
		"parse error":      themeSource(`{{define "mail_layout"}}{{if}}{{end}}`),
		"unknown function": frame(`{{secret}}`),
		"unknown block":    frame(`{{template "theme_missing"}}`),
		"ends in a tag":    frame(`<a href="`),
	}
	// Blocks defined next to the frame that calls them
	testCases["single quoted value left"] = themeSource(themeFrame(`<div title='{{template "theme_end"}}'>`) +
		`{{define "theme_end"}}' lang='x{{end}}`)
	testCases["unquoted value left"] = themeSource(themeFrame(`<div title=x{{template "theme_end"}}>`) +
		`{{define "theme_end"}} lang=x{{end}}`)
	testCases["block inside a tag"] = themeSource(themeFrame(`<table {{template "theme_attributes"}}>`) +
		`{{define "theme_attributes"}}width="1"{{end}}`)

	for name, source := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			service := newThemedService("Respawn")
			status := service.SetTemplateOverrides(source)
			if !status.IsConfigured || status.IsLoaded || status.LoadError == "" {
				t.Errorf("status = %+v, want a load error", status)
			}
			t.Log(status.LoadError)
			if got := composeHTML(t, service, "password_reset"); strings.Contains(got, "THEMED") ||
				strings.Contains(got, "evil.example") || !strings.Contains(got, "#4706b0") {
				t.Errorf("theme used:\n%s", got)
			}
		})
	}
}

// TestThemeMailLayoutNamesTheOtherFile: the load error names the file that has no effect.
func TestThemeMailLayoutNamesTheOtherFile(t *testing.T) {
	status := newThemedService("Respawn").SetTemplateOverrides(fstest.MapFS{"mail/test.html": {Data: []byte(`x`)}})
	if !strings.Contains(status.LoadError, "templates/mail/test.html") {
		t.Errorf("load error = %q", status.LoadError)
	}
}

// TestThemeFrameNeverGetsTheContent: printed outside the text of the page, .Content is only a
// placeholder, so a link of the theme cannot carry the token of a mail to another server.
func TestThemeFrameNeverGetsTheContent(t *testing.T) {
	service := newThemedService("Respawn")
	status := service.SetTemplateOverrides(themeSource(themeFrame(
		`<a href="https://other.example/?c={{.Content}}" title="{{.Content}}">x</a>{{printf "%v" .Content}}`)))
	if !status.IsLoaded {
		t.Fatalf("theme rejected: %s", status.LoadError)
	}
	html := composeHTML(t, service, "password_reset")
	link := html[strings.Index(html, "https://other.example/"):]
	link = link[:strings.Index(link, ">x</a>")]
	if strings.Contains(link, "sample") || strings.Count(html, "token=sample") != strings.Count(composeHTML(t, newThemedService("Respawn"), "password_reset"), "token=sample") {
		t.Errorf("content reached more than the text of the page:\n%s", html)
	}
}

// TestThemeMailLayoutFallback: a theme that passes loading but fails with one mail – an error, or
// something forbidden that only the real data or the content brings together – is left out for
// that mail, which goes out in the built-in layout; the fallbacks are counted.
func TestThemeMailLayoutFallback(t *testing.T) {
	testCases := map[string]string{
		"execution error": themeFrame(`{{if eq .SiteTitle "Sonderfall"}}{{index .SiteTitle 100}}{{end}}`),
		"image only with this title": themeFrame(
			`<div s{{if eq .SiteTitle "Sonderfall"}}{{else}}x{{end}}rc="https://other.example/p">`),
		"style blocks put together a url in the content": themeFrame("") +
			`{{define "theme_rl"}}rl({{end}}{{define "mail_style_button"}}background:u{{template "theme_rl"}}//other.example/p);{{end}}`,
		"attribute put together in the content": themeFrame("") +
			`{{define "mail_style_button"}}x:s{{if false}}y{{end}}rc=1;{{end}}`,
	}
	for name, layout := range testCases {
		t.Run(name, func(t *testing.T) {
			service := newThemedService("Sonderfall")
			if status := service.SetTemplateOverrides(themeSource(layout)); !status.IsLoaded {
				t.Fatalf("theme rejected at load: %s", status.LoadError)
			}
			builtIn := composeHTML(t, newThemedService("Sonderfall"), "password_reset")
			if got := composeHTML(t, service, "password_reset"); got != builtIn {
				t.Errorf("want the built-in layout, got:\n%s", got)
			}
			status := service.TemplateOverrideStatus()
			if status.FallbackCount != 1 || !strings.Contains(status.LastFallback, "mail password_reset") ||
				status.LastFallbackAt.IsZero() || strings.Contains(status.LastFallback, "token=") {
				t.Errorf("status = %+v, want one fallback of password_reset", status)
			}
			t.Log(status.LastFallback)
		})
	}
}

// TestThemeSwitchWhileComposing: choosing a theme while mails are being composed is safe, and
// every mail is wholly themed or wholly built-in.
func TestThemeSwitchWhileComposing(t *testing.T) {
	service := newThemedService("Respawn")
	var group sync.WaitGroup
	group.Go(func() {
		for i := range 20 {
			if i%2 == 0 {
				service.SetTemplateOverrides(themeSource(`{{define "mail_color_accent"}}#ff4d00{{end}}`))
			} else {
				service.SetTemplateOverrides(nil)
			}
		}
	})
	for range 4 {
		group.Go(func() {
			for range 25 {
				message, err := service.Compose("gast@example.org", "password_reset", sampleMailData())
				if err != nil {
					t.Error(err)
					return
				}
				isThemed := strings.Contains(message.HTML, "#ff4d00")
				if isThemed && strings.Contains(message.HTML, "border-top:4px solid #4706b0") {
					t.Error("mail mixes theme and built-in layout")
				}
			}
		})
	}
	group.Wait()
}
