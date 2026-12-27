package news

import (
	"testing"
	"time"
)

// TestRevisionSnapshot checks the stored settings of a news post: language-neutral
// values that migration 0007_revisions writes in the same form.
func TestRevisionSnapshot(t *testing.T) {
	publishedAt := time.Date(2026, 11, 13, 18, 0, 0, 500, time.FixedZone("CET", 3600))
	snapshot := revisionSnapshot(Post{Title: "T", IsPinned: true, PublishedAt: &publishedAt})
	if got, want := snapshot.Settings[settingPublishedAt], "2026-11-13T17:00:00Z"; got != want {
		t.Errorf("published_at = %q, want %q", got, want)
	}
	if got := snapshot.Settings[settingIsPinned]; got != "true" {
		t.Errorf("is_pinned = %q, want true", got)
	}
	if got := len(snapshot.Settings); got != 2 {
		t.Errorf("snapshot has %d settings, want 2 (the notification switch is not versioned)", got)
	}
	if got := revisionSnapshot(Post{}).Settings[settingPublishedAt]; got != "draft" {
		t.Errorf("draft: published_at = %q", got)
	}
}

// TestDescribeRevisionSetting checks the readable labels of the version list.
func TestDescribeRevisionSetting(t *testing.T) {
	handler := &Handler{location: time.UTC}
	tests := []struct{ name, value, wantLabel, wantValue string }{
		{settingIsPinned, "true", "Angepinnt", "ja"},
		{settingIsPinned, "false", "Angepinnt", "nein"},
		{settingPublishedAt, "draft", "Veröffentlichung", "Entwurf"},
		{settingPublishedAt, "2026-11-13T17:00:00Z", "Veröffentlichung", "ab 13.11.2026, 17:00 Uhr"},
	}
	for _, test := range tests {
		label, value := handler.describeRevisionSetting(test.name, test.value)
		if label != test.wantLabel || value != test.wantValue {
			t.Errorf("%s=%s: %q/%q, want %q/%q", test.name, test.value, label, value, test.wantLabel, test.wantValue)
		}
	}
}
