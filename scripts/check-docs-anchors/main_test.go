package main

import "testing"

// TestAnchorOfHeading compares with the anchors Gitea's renderer produced for the same
// headings (POST /api/v1/markdown, checked 2026-11-21).
func TestAnchorOfHeading(t *testing.T) {
	cases := map[string]string{
		"Do's and Don'ts":               "dos-and-donts",
		"Event löschen":                 "event-löschen",
		"Mit PayPal bezahlen (25,00 €)": "mit-paypal-bezahlen-2500-",
		"A  –  B / C":                   "a----b--c",
		"Größere Features in Teilen":    "größere-features-in-teilen",
		"[Discord](discord.md) und Bot": "discord-und-bot",
		"`make e2e` starten":            "make-e2e-starten",
	}
	for headingText, wantedAnchor := range cases {
		if anchor := anchorOfHeading(headingText); anchor != wantedAnchor {
			t.Errorf("anchorOfHeading(%q) = %q, want %q", headingText, anchor, wantedAnchor)
		}
	}
}

// TestCollectHeadingAnchorsNumbersRepeats checks the suffixes of repeated headings.
func TestCollectHeadingAnchorsNumbersRepeats(t *testing.T) {
	anchors := collectHeadingAnchors([]markdownLine{
		{number: 1, text: "## Beispiel"},
		{number: 2, text: "### Beispiel"},
		{number: 3, text: "Text, keine Überschrift"},
	})
	for _, anchor := range []string{"beispiel", "beispiel-1"} {
		if !anchors[anchor] {
			t.Errorf("anchor %q missing in %v", anchor, anchors)
		}
	}
}
