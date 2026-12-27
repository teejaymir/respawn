package web

import (
	"strings"
	"testing"
)

// TestFullScreenPageLeavesOutTheFrame checks that a full screen page has no banner, header and
// footer but keeps the content area, while every other page keeps all of them.
func TestFullScreenPageLeavesOutTheFrame(t *testing.T) {
	renderer := newSponsorTestRenderer(t, nil)
	frame := []string{`class="site-banner"`, `class="site-header"`, `class="site-footer"`}
	for _, isFullScreen := range []bool{false, true} {
		page := renderPageAt(renderer, "/news", "error", PageData{IsFullScreen: isFullScreen, Data: ErrorData{Status: 404}})
		for _, part := range frame {
			if strings.Contains(page, part) == isFullScreen {
				t.Errorf("IsFullScreen %v: %s present = %v", isFullScreen, part, !isFullScreen)
			}
		}
		if !strings.Contains(page, `id="main"`) {
			t.Errorf("IsFullScreen %v: content area missing", isFullScreen)
		}
	}
}
