package web

// ---------- Display formats for dates, times and decimal numbers ----------
//
// The formats are set site-wide under Admin → Darstellung (package site) and
// reach this package via Options.Formats. Go formats the numbers according to
// them; the words (weekdays, "Uhr", "Std.") come from the messages format.*.
// Every helper here reads the current formats, so a change applies to the next
// page without a restart.

import (
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"respawn/internal/messages"
	"respawn/internal/textcheck"
)

// Values of Formats.Date, Formats.Time and Formats.DecimalSeparator – stored as
// they are in the site settings.
const (
	DateFormatDayMonthYear = "day_month_year" // 13.11.2026
	DateFormatISO          = "iso"            // 2026-11-13
	TimeFormat24Hour       = "24_hour"        // 18:00
	TimeFormat12Hour       = "12_hour"        // 6:00 PM
	DecimalComma           = "comma"          // 1,5
	DecimalPoint           = "point"          // 1.5
)

// nonBreakingSpace keeps date and time parts together when a line wraps.
const nonBreakingSpace = "\u00a0"

// Formats are the display formats for dates, times and decimal numbers.
type Formats struct {
	Date             string // DateFormatDayMonthYear or DateFormatISO
	Time             string // TimeFormat24Hour or TimeFormat12Hour
	DecimalSeparator string // DecimalComma or DecimalPoint
}

// DefaultFormats are the formats without a setting: German style.
func DefaultFormats() Formats {
	return Formats{Date: DateFormatDayMonthYear, Time: TimeFormat24Hour, DecimalSeparator: DecimalComma}
}

// IsValid reports whether all three values are known ones.
func (formats Formats) IsValid() bool {
	return (formats.Date == DateFormatDayMonthYear || formats.Date == DateFormatISO) &&
		(formats.Time == TimeFormat24Hour || formats.Time == TimeFormat12Hour) &&
		(formats.DecimalSeparator == DecimalComma || formats.DecimalSeparator == DecimalPoint)
}

// formatsSource returns the current formats; NewRenderer sets it from Options.Formats.
// An atomic pointer, because the helpers are called from every request.
var formatsSource atomic.Pointer[func() Formats]

// currentFormats returns the formats to use now – the defaults without a source
// (e.g. in unit tests) or with an invalid setting.
func currentFormats() Formats {
	if source := formatsSource.Load(); source != nil {
		if formats := (*source)(); formats.IsValid() {
			return formats
		}
	}
	return DefaultFormats()
}

// ---------- Layouts ----------

// dateLayout is the Go layout of a full date.
func (formats Formats) dateLayout() string {
	if formats.Date == DateFormatISO {
		return "2006-01-02"
	}
	return "02.01.2006"
}

// shortDateLayout is the Go layout of a date without year (short specifications).
func (formats Formats) shortDateLayout() string {
	if formats.Date == DateFormatISO {
		return "01-02"
	}
	return "02.01."
}

// timeLayout is the Go layout of a time of day.
func (formats Formats) timeLayout() string {
	if formats.Time == TimeFormat12Hour {
		return "3:04 PM"
	}
	return "15:04"
}

// secondsLayout is timeLayout with seconds.
func (formats Formats) secondsLayout() string {
	if formats.Time == TimeFormat12Hour {
		return "3:04:05 PM"
	}
	return "15:04:05"
}

// separator returns the decimal separator as a character.
func (formats Formats) separator() string {
	if formats.DecimalSeparator == DecimalPoint {
		return "."
	}
	return ","
}

// DecimalSeparator returns the current decimal separator ("," or "."), e.g. for
// highscore values (competition.FormatScoreValue).
func DecimalSeparator() string {
	return currentFormats().separator()
}

// NumberSeparators are the characters for decimal places and thousands – the
// thousands separator is always the other one. Messages and templates use them
// for example numbers in hints ("1:23,456", "12.500").
type NumberSeparators struct {
	Decimal   string
	Thousands string
}

// CurrentSeparators returns the separators of the current display setting.
func CurrentSeparators() NumberSeparators {
	if DecimalSeparator() == "." {
		return NumberSeparators{Decimal: ".", Thousands: ","}
	}
	return NumberSeparators{Decimal: ",", Thousands: "."}
}

// ---------- Dates and times ----------

// FormatDate returns a date without converting the time zone ("13.11.2026") –
// for pure dates (DATE columns), where midnight UTC must not become the previous day.
func FormatDate(day time.Time) string {
	return day.Format(currentFormats().dateLayout())
}

// FormatTime returns the time of day of moment in location ("18:00").
func FormatTime(moment time.Time, location *time.Location) string {
	return moment.In(location).Format(currentFormats().timeLayout())
}

// FormatTimeWithSeconds returns the time of day of moment in location for comparing two clocks
// (message format.clock_time, e.g. "18:00:24 Uhr").
func FormatTimeWithSeconds(moment time.Time, location *time.Location) string {
	formats := currentFormats()
	return messages.TextWith("format.clock_time", map[string]any{
		"Time":         moment.In(location).Format(formats.secondsLayout()),
		"IsTwelveHour": formats.Time == TimeFormat12Hour,
	})
}

// FormatDateTime returns date and time of moment in location as the pages show it
// (message format.date_time, e.g. "13.11.2026, 18:00 Uhr").
func FormatDateTime(moment time.Time, location *time.Location) string {
	formats := currentFormats()
	localMoment := moment.In(location)
	return messages.TextWith("format.date_time", map[string]any{
		"Date":         localMoment.Format(formats.dateLayout()),
		"Time":         localMoment.Format(formats.timeLayout()),
		"IsTwelveHour": formats.Time == TimeFormat12Hour,
	})
}

// FormatPeriod describes the period from start to end in location as the pages show it
// (template helper formatPeriod), e.g. "Sa., 14.11.2026, 10:00 – 18:00 Uhr" – for texts built
// in Go such as notification mails.
func FormatPeriod(start, end time.Time, location *time.Location) string {
	return formatPeriod(start.In(location), end.In(location))
}

// formatPeriod describes a period with weekday. If it ends on the same day,
// the date is named only once ("Sa., 14.11.2026, 10:00 – 18:00 Uhr").
// Both times must already be in the desired time zone.
//
// Within start and end there are non-breaking spaces: if it gets tight,
// the period breaks only at the "–", not in the middle of the date.
func formatPeriod(start, end time.Time) string {
	formats := currentFormats()
	formatDay := func(moment time.Time) string {
		return messages.TextWith("format.weekday_abbreviation", int(moment.Weekday())) + "," + nonBreakingSpace +
			moment.Format(formats.dateLayout())
	}
	formatMoment := func(moment time.Time, withDay, withUnit bool) string {
		formatted := strings.ReplaceAll(moment.Format(formats.timeLayout()), " ", nonBreakingSpace) // "6:00 PM"
		if withDay {
			formatted = formatDay(moment) + "," + nonBreakingSpace + formatted
		}
		if withUnit {
			formatted = messages.TextWith("format.clock_time", map[string]any{
				"Time": formatted, "IsTwelveHour": formats.Time == TimeFormat12Hour,
			})
		}
		return formatted
	}
	if formatDay(start) == formatDay(end) {
		return formatMoment(start, true, false) + " – " + formatMoment(end, false, true)
	}
	return formatMoment(start, true, true) + " – " + formatMoment(end, true, true)
}

// ---------- Short time specifications ----------
//
// Short formats with weekday without a period ("Sa 21.11., 14:00"), as shown by the
// team planning (events) and the tournament bracket (tournaments).

// shortWeekday returns the weekday without a period for short time specifications
// (message format.weekday_short, e.g. "Fr").
func shortWeekday(day time.Weekday) string {
	return messages.TextWith("format.weekday_short", int(day))
}

// FormatWeekdayTime returns weekday, date and time of moment in location,
// e.g. "Fr 13.11., 18:00". The date is included because attendance windows
// and tournaments span several days – the weekday alone would not be unambiguous.
func FormatWeekdayTime(moment time.Time, location *time.Location) string {
	formats := currentFormats()
	localMoment := moment.In(location)
	return shortWeekday(localMoment.Weekday()) + " " + localMoment.Format(formats.shortDateLayout()) + ", " +
		localMoment.Format(formats.timeLayout())
}

// FormatWeekdayDate returns weekday and date of day without converting the
// time zone ("Fr 13.11.") – day is already a day in the time zone of the display.
func FormatWeekdayDate(day time.Time) string {
	return shortWeekday(day.Weekday()) + " " + day.Format(currentFormats().shortDateLayout())
}

// ---------- Decimal numbers ----------

// FormatDecimal returns a number with the current decimal separator and at most
// decimals decimal places, without trailing zeros ("1,5", "2").
func FormatDecimal(value float64, decimals int) string {
	formatted := strconv.FormatFloat(value, 'f', decimals, 64)
	if strings.Contains(formatted, ".") {
		formatted = strings.TrimRight(strings.TrimRight(formatted, "0"), ".")
	}
	return strings.Replace(formatted, ".", currentFormats().separator(), 1)
}

// FormatHours returns a length in minutes as hours without unit ("1,5") – for
// ranges like "2–6 Std.".
func FormatHours(minutes int) string {
	return FormatDecimal(float64(minutes)/60, 2)
}

// FormatDurationHours returns a length in minutes as hours with unit ("1,5 Std.").
func FormatDurationHours(minutes int) string {
	return messages.TextWith("format.duration_hours", FormatHours(minutes))
}

// ---------- Amounts of money ----------

// FormatEuroCents returns an amount in cents as the pages show it, with two decimal places,
// the current decimal separator and the currency sign (message format.euro, e.g. "25,00 €").
// Thousands are not grouped – entry fees stay far below that. PayPal gets its amounts from
// paypal.FormatAmount instead, always with a dot.
func FormatEuroCents(cents int) string {
	sign := ""
	if cents < 0 {
		sign, cents = "-", -cents
	}
	amount := sign + strconv.Itoa(cents/100) + currentFormats().separator() + fmt.Sprintf("%02d", cents%100)
	return messages.TextWith("format.euro", amount)
}

// ---------- Text ----------

// TruncateRunes cuts text to at most maxRunes characters – characters, not bytes, so no
// UTF-8 sequence is split. Used where text from outside (error messages, names from Discord)
// must fit a database limit. Packages that web imports (auth) use textcheck.Truncate directly.
func TruncateRunes(text string, maxRunes int) string {
	return textcheck.Truncate(text, maxRunes)
}
