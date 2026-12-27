// Highscore tournament mode: reading and displaying values (points or time) and
// building the leaderboard from the submissions. Everything here is pure (without
// database), so it can be tested table-driven; the store and handlers
// in tournaments use it for submitting, confirming and displaying.

package competition

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ---------- Data model ----------

// Status of a submission (column status in tournament_highscore_entries).
const (
	HighscoreSubmitted = "submitted" // submitted, waiting for the orga
	HighscoreConfirmed = "confirmed" // confirmed by the orga, counts for the leaderboard
	HighscoreRejected  = "rejected"  // rejected or withdrawn (with a reason)
)

// HighscoreAttempt is a submission, as far as the leaderboard needs it
// (the store translates its rows – with names, note, check – into this).
type HighscoreAttempt struct {
	TeamID      int64
	Value       int64  // points or milliseconds
	Status      string // HighscoreSubmitted, HighscoreConfirmed, HighscoreRejected
	SubmittedAt time.Time
}

// HighscoreTeam is a team, as the leaderboard needs it. Label only passes
// through into the row (team name or nickname, built by the caller).
type HighscoreTeam struct {
	ID             int64
	Label          string
	IsDisqualified bool
}

// HighscoreRow is a row of the leaderboard: a team with its best
// confirmed value.
type HighscoreRow struct {
	Rank            int // 1, 2, … consecutive
	TeamID          int64
	Label           string // HighscoreTeam.Label
	BestValue       int64
	BestSubmittedAt time.Time // time of the submission of the best value (tie: earlier one ranks higher)
	ConfirmedCount  int       // number of confirmed values of the team
}

// ---------- Reading values ----------

// Limits of the values: points up to just under one billion, times up to 999 hours.
const (
	maxPointsValue        = 999_999_999
	maxTimeValueMillis    = 999*3_600_000 + 59*60_000 + 59*1000 + 999
	millisecondsPerSecond = 1000
)

// Errors of ParseScoreValue. The package stays free of UI texts: the package
// tournaments translates these errors into messages for the form field.
var (
	// ErrValueMissing: nothing was entered.
	ErrValueMissing = errors.New("value missing")
	// ErrTimeFormat: the time does not match any of the accepted patterns.
	ErrTimeFormat = errors.New("invalid time format")
	// ErrTimeColonParts: minutes or seconds after a colon are not two digits or not below 60.
	ErrTimeColonParts = errors.New("minutes and seconds after a colon must be two digits below 60")
	// ErrTimeTooLong: the time exceeds the maximum.
	ErrTimeTooLong = errors.New("time too long")
	// ErrPointsFormat: the points are not a whole number (with optional thousands separators).
	ErrPointsFormat = errors.New("invalid points format")
	// ErrPointsTooHigh: the points exceed the maximum.
	ErrPointsTooHigh = errors.New("points too high")
)

// ParseScoreValue reads an entered value of the score kind:
//   - Points: whole number 0–999 999 999, thousands separators and spaces
//     allowed ("1.250" = 1250).
//   - Time: ss, ss,mmm, m:ss,mmm or h:mm:ss,mmm (comma or dot, 0–3
//     decimal places); returns milliseconds ("1:23,4" = 83 400). Only the
//     first part may be 60 or more.
//
// The error is one of the Err… values above.
func ParseScoreValue(kind, input string) (int64, error) {
	text := strings.TrimSpace(input)
	if text == "" {
		return 0, ErrValueMissing
	}
	if kind == ScoreKindTime {
		return parseTimeValue(text)
	}
	return parsePointsValue(text)
}

// parsePointsValue reads points. Dot, comma and space are thousands separators
// (both display settings are accepted); a separator is only accepted if exactly
// three digits follow – so "1.5" is not silently turned into 15.
func parsePointsValue(text string) (int64, error) {
	isSeparator := func(character rune) bool { return character == '.' || character == ',' || character == ' ' }
	groups := strings.FieldsFunc(text, isSeparator)
	firstCharacter, lastCharacter := []rune(text)[0], []rune(text)[len([]rune(text))-1]
	if len(groups) == 0 || isSeparator(firstCharacter) || isSeparator(lastCharacter) ||
		strings.Contains(text, "..") || strings.Contains(text, ",,") {
		return 0, ErrPointsFormat
	}
	for i, group := range groups {
		if !isDigits(group) || (i > 0 && len(group) != 3) {
			return 0, ErrPointsFormat
		}
	}
	digits := strings.Join(groups, "")
	if len(digits) > 9 {
		return 0, ErrPointsTooHigh
	}
	value, err := strconv.ParseInt(digits, 10, 64)
	if err != nil {
		return 0, ErrPointsFormat
	}
	return value, nil
}

// parseTimeValue reads a time in milliseconds (pattern see ParseScoreValue).
func parseTimeValue(text string) (int64, error) {
	// 1. Split off the decimal places (comma or dot, 0–3 digits)
	wholePart, fractionPart := text, ""
	if index := strings.LastIndexAny(text, ",."); index >= 0 {
		wholePart, fractionPart = text[:index], text[index+1:]
		if len(fractionPart) > 3 || (fractionPart != "" && !isDigits(fractionPart)) {
			return 0, ErrTimeFormat
		}
	}
	milliseconds := int64(0)
	if fractionPart != "" {
		fraction, _ := strconv.ParseInt(fractionPart, 10, 64)
		for range 3 - len(fractionPart) {
			fraction *= 10 // "4" = 400 ms, "04" = 40 ms
		}
		milliseconds = fraction
	}

	// 2. Hours, minutes, seconds: at most three parts, only the first without upper limit
	parts := strings.Split(wholePart, ":")
	if len(parts) > 3 {
		return 0, ErrTimeFormat
	}
	totalSeconds := int64(0)
	for i, part := range parts {
		if !isDigits(part) || len(part) > 3 {
			return 0, ErrTimeFormat
		}
		number, _ := strconv.ParseInt(part, 10, 64)
		if i > 0 && (number >= 60 || len(part) != 2) {
			return 0, ErrTimeColonParts
		}
		totalSeconds = totalSeconds*60 + number
	}
	value := totalSeconds*millisecondsPerSecond + milliseconds
	if value > maxTimeValueMillis {
		return 0, ErrTimeTooLong
	}
	return value, nil
}

// isDigits reports whether text is not empty and consists only of the digits 0–9.
func isDigits(text string) bool {
	if text == "" {
		return false
	}
	for _, character := range text {
		if character < '0' || character > '9' {
			return false
		}
	}
	return true
}

// ---------- Displaying values ----------

// FormatScoreValue shows a value of the score kind: points with
// thousands separators ("1.250"), times as m:ss,mmm or h:mm:ss,mmm
// ("0:45,120", "1:23,456", "1:02:03,400"). decimalSeparator is "," or "." (display
// setting); the thousands separator of points is the other one.
func FormatScoreValue(kind string, value int64, decimalSeparator string) string {
	thousandsSeparator := "."
	if decimalSeparator == "." {
		thousandsSeparator = ","
	}
	if kind == ScoreKindTime {
		milliseconds := value % millisecondsPerSecond
		totalSeconds := value / millisecondsPerSecond
		hours, minutes, seconds := totalSeconds/3600, totalSeconds/60%60, totalSeconds%60
		if hours > 0 {
			return fmt.Sprintf("%d:%02d:%02d%s%03d", hours, minutes, seconds, decimalSeparator, milliseconds)
		}
		return fmt.Sprintf("%d:%02d%s%03d", minutes, seconds, decimalSeparator, milliseconds)
	}
	digits := strconv.FormatInt(value, 10)
	var grouped strings.Builder
	for i, digit := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			grouped.WriteString(thousandsSeparator)
		}
		grouped.WriteRune(digit)
	}
	return grouped.String()
}

// ---------- Leaderboard ----------

// isBetterScore reports whether first is really better than second: for points
// higher, for times shorter.
func isBetterScore(kind string, first, second int64) bool {
	if kind == ScoreKindTime {
		return first < second
	}
	return first > second
}

// BuildHighscoreRanking builds the leaderboard: per team the best confirmed
// value (on equal values the one submitted earlier), sorted by value and on a
// tie by time (earlier one ranks higher). Teams without a confirmed value and
// disqualified teams are missing; ranks run consecutively from 1.
func BuildHighscoreRanking(attempts []HighscoreAttempt, teams []HighscoreTeam, kind string) []HighscoreRow {
	// 1. Look up the teams; do not even include disqualified ones
	teamByID := map[int64]HighscoreTeam{}
	for _, team := range teams {
		if !team.IsDisqualified {
			teamByID[team.ID] = team
		}
	}

	// 2. Best value per team
	rowByTeamID := map[int64]*HighscoreRow{}
	for _, attempt := range attempts {
		team, isRanked := teamByID[attempt.TeamID]
		if attempt.Status != HighscoreConfirmed || !isRanked {
			continue
		}
		row := rowByTeamID[attempt.TeamID]
		if row == nil {
			row = &HighscoreRow{TeamID: team.ID, Label: team.Label, BestValue: attempt.Value, BestSubmittedAt: attempt.SubmittedAt}
			rowByTeamID[attempt.TeamID] = row
		} else if isBetterScore(kind, attempt.Value, row.BestValue) ||
			(attempt.Value == row.BestValue && attempt.SubmittedAt.Before(row.BestSubmittedAt)) {
			row.BestValue, row.BestSubmittedAt = attempt.Value, attempt.SubmittedAt
		}
		row.ConfirmedCount++
	}

	// 3. Sort: value, then time, finally team ID (fixed order when reloading)
	rows := make([]HighscoreRow, 0, len(rowByTeamID))
	for _, row := range rowByTeamID {
		rows = append(rows, *row)
	}
	slices.SortFunc(rows, func(first, second HighscoreRow) int {
		switch {
		case isBetterScore(kind, first.BestValue, second.BestValue):
			return -1
		case isBetterScore(kind, second.BestValue, first.BestValue):
			return 1
		}
		if comparison := first.BestSubmittedAt.Compare(second.BestSubmittedAt); comparison != 0 {
			return comparison
		}
		return cmp.Compare(first.TeamID, second.TeamID)
	})
	for i := range rows {
		rows[i].Rank = i + 1
	}
	return rows
}
