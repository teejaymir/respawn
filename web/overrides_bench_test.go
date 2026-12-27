package web

import (
	"io/fs"
	"os"
	"testing"
	"testing/fstest"
)

// BenchmarkSetTemplateOverrides measures how long loading a theme takes: the example theme Signal
// (which only brings mail layouts, so no page template is parsed or escaped) and a theme with its
// own layout, a fragment and a page, which makes every page set parse and escape.
func BenchmarkSetTemplateOverrides(b *testing.B) {
	renderer := newTestRenderer(b, nil, false)
	themes := map[string]fs.FS{
		"signal": os.DirFS("../deploy/themes/signal/templates"),
		"layout and fragment": fstest.MapFS{
			"layouts/theme.html":  {Data: []byte(themedBase)},
			"partials/theme.html": {Data: []byte(`{{define "pagination"}}<a class="{{template "theme_class"}}">next</a>{{end}}{{define "theme_class"}}theme-link{{end}}`)},
		},
	}
	for name, source := range themes {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				if status := renderer.SetTemplateOverrides(source); status.LoadError != "" {
					b.Fatal(status.LoadError)
				}
			}
		})
	}
}
