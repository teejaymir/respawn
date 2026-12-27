// Tests for helper functions of the renderer.

package web

import (
	"strings"
	"testing"
	"time"
)

// TestFormatPeriod checks periods on one and across several days and that only
// it can break at the "–".
func TestFormatPeriod(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	testCases := []struct {
		start, end time.Time
		expected   string
	}{
		{
			time.Date(2026, 11, 13, 18, 0, 0, 0, berlin), time.Date(2026, 11, 15, 14, 0, 0, 0, berlin),
			"Fr., 13.11.2026, 18:00 Uhr – So., 15.11.2026, 14:00 Uhr",
		},
		{
			time.Date(2026, 11, 14, 10, 0, 0, 0, berlin), time.Date(2026, 11, 14, 18, 30, 0, 0, berlin),
			"Sa., 14.11.2026, 10:00 – 18:30 Uhr",
		},
	}
	for _, testCase := range testCases {
		// The expectation is written with normal spaces, which is more readable
		formatted := strings.ReplaceAll(formatPeriod(testCase.start, testCase.end), "\u00a0", " ")
		if formatted != testCase.expected {
			t.Errorf("formatPeriod = %q, want %q", formatted, testCase.expected)
		}
		if spaces := strings.Count(formatPeriod(testCase.start, testCase.end), " "); spaces != 2 {
			t.Errorf("%d regular spaces, want 2 (only around the dash)", spaces)
		}
	}
}
