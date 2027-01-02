package web

// Tests for the display formats and text helpers in formats.go.

import (
	"strings"
	"testing"
	"time"
)

// TestFormatWeekdayTime checks weekday, date and conversion into the time zone.
func TestFormatWeekdayTime(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("time zone data missing:", err)
	}
	moment := time.Date(2026, 11, 13, 17, 0, 0, 0, time.UTC)
	if got := FormatWeekdayTime(moment, berlin); got != "Fr 13.11., 18:00" {
		t.Errorf("FormatWeekdayTime = %q", got)
	}
}

// TestFormatTimeWithSeconds checks the time zone and the unit.
func TestFormatTimeWithSeconds(t *testing.T) {
	moment := time.Date(2026, 11, 13, 18, 5, 7, 0, time.UTC)
	if got := FormatTimeWithSeconds(moment, time.FixedZone("CET", 3600)); got != "19:05:07\u00a0Uhr" {
		t.Errorf("FormatTimeWithSeconds = %q", got)
	}
}

// TestFormatWeekdayDate checks the label of a day line.
func TestFormatWeekdayDate(t *testing.T) {
	if got := FormatWeekdayDate(time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC)); got != "So 15.11." {
		t.Errorf("FormatWeekdayDate = %q", got)
	}
}

// TestFormatDurationHours checks whole and half hours.
func TestFormatDurationHours(t *testing.T) {
	cases := map[int]string{240: "4 Std.", 90: "1,5 Std.", 0: "0 Std.", 45: "0,75 Std."}
	for minutes, want := range cases {
		if got := FormatDurationHours(minutes); got != want {
			t.Errorf("FormatDurationHours(%d) = %q, want %q", minutes, got, want)
		}
	}
}

// useFormats sets the display formats for one test and restores the previous
// source afterwards.
func useFormats(t *testing.T, formats Formats) {
	t.Helper()
	previousSource := formatsSource.Load()
	source := func() Formats { return formats }
	formatsSource.Store(&source)
	t.Cleanup(func() { formatsSource.Store(previousSource) })
}

// TestAlternativeFormats checks ISO dates, 12-hour times and the decimal point.
func TestAlternativeFormats(t *testing.T) {
	useFormats(t, Formats{Date: DateFormatISO, Time: TimeFormat12Hour, DecimalSeparator: DecimalPoint})
	moment := time.Date(2026, 11, 13, 18, 5, 0, 0, time.UTC)
	cases := map[string]string{
		FormatDate(moment):                                         "2026-11-13",
		FormatTime(moment, time.UTC):                               "6:05 PM",
		FormatDateTime(moment, time.UTC):                           "2026-11-13, 6:05 PM",
		FormatTimeWithSeconds(moment.Add(7*time.Second), time.UTC): "6:05:07 PM",
		FormatWeekdayTime(moment, time.UTC):                        "Fr 11-13, 6:05 PM",
		FormatWeekdayDate(moment):                                  "Fr 11-13",
		FormatDurationHours(90):                                    "1.5 Std.",
		DecimalSeparator():                                         ".",
		strings.ReplaceAll(formatPeriod(moment, moment.Add(2*time.Hour)), "\u00a0", " "): "Fr., 2026-11-13, 6:05 PM – 8:05 PM",
	}
	for got, want := range cases {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

// TestInvalidFormatsFallBack checks that an unknown setting falls back to the defaults.
func TestInvalidFormatsFallBack(t *testing.T) {
	useFormats(t, Formats{Date: "unknown", Time: TimeFormat12Hour, DecimalSeparator: DecimalPoint})
	if got := FormatDateTime(time.Date(2026, 11, 13, 18, 0, 0, 0, time.UTC), time.UTC); got != "13.11.2026, 18:00 Uhr" {
		t.Errorf("FormatDateTime with invalid formats = %q", got)
	}
}

// TestFormatDecimal checks rounding and trailing zeros.
func TestFormatDecimal(t *testing.T) {
	cases := map[float64]string{1.5: "1,5", 2: "2", 0.333: "0,33", 1024.0 / 1000: "1,02"}
	for value, want := range cases {
		if got := FormatDecimal(value, 2); got != want {
			t.Errorf("FormatDecimal(%v) = %q, want %q", value, got, want)
		}
	}
}

// TestFormatEuroCents checks two decimal places, the separator of the display setting and
// the non-breaking space before the euro sign.
func TestFormatEuroCents(t *testing.T) {
	cases := map[int]string{2500: "25,00\u00a0€", 1250: "12,50\u00a0€", 5: "0,05\u00a0€", 0: "0,00\u00a0€", 100000: "1000,00\u00a0€"}
	for cents, want := range cases {
		if got := FormatEuroCents(cents); got != want {
			t.Errorf("FormatEuroCents(%d) = %q, want %q", cents, got, want)
		}
	}
	useFormats(t, Formats{Date: DateFormatISO, Time: TimeFormat12Hour, DecimalSeparator: DecimalPoint})
	if got := FormatEuroCents(2550); got != "25.50\u00a0€" {
		t.Errorf("FormatEuroCents with decimal point = %q", got)
	}
}

// TestParseEuroCents checks the accepted spellings and the refused ones.
func TestParseEuroCents(t *testing.T) {
	valid := map[string]int{
		"25": 2500, "25,5": 2550, "25,50": 2550, "25.50": 2550, " 25,00 € ": 2500, "€25": 2500,
		"0": 0, "0,05": 5, "12,5": 1250, "100000": 10000000, "007": 700,
	}
	for value, want := range valid {
		got, isValid := ParseEuroCents(value)
		if !isValid || got != want {
			t.Errorf("ParseEuroCents(%q) = %d, %v; want %d, true", value, got, isValid, want)
		}
	}
	for _, value := range []string{"", "-1", "abc", "25,555", "1.000,00", "1,000.00", "25,", ",5", "2 5", "+5",
		"25 EUR", "12345678", "1e3", "€"} {
		if got, isValid := ParseEuroCents(value); isValid {
			t.Errorf("ParseEuroCents(%q) = %d, true; want invalid", value, got)
		}
	}
}

// TestTruncateRunes checks that text is shortened by characters, never inside a multi-byte one.
func TestTruncateRunes(t *testing.T) {
	testCases := []struct {
		text     string
		maxRunes int
		want     string
	}{
		{"anna", 10, "anna"},
		{"anna", 4, "anna"},
		{"anna", 2, "an"},
		{"äöü", 2, "äö"},
		{"🎮🎮🎮", 1, "🎮"},
		{"", 3, ""},
		{"anna", 0, ""},
	}
	for _, testCase := range testCases {
		if got := TruncateRunes(testCase.text, testCase.maxRunes); got != testCase.want {
			t.Errorf("TruncateRunes(%q, %d) = %q, want %q", testCase.text, testCase.maxRunes, got, testCase.want)
		}
	}
}
