// Helpers for requests: IDs from the path, page numbers and paging in lists,
// numbers as well as date and time in form fields.

package web

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// PathID reads a positive number from a placeholder of the path (e.g. {id}).
// found is false for missing, invalid or non-positive values – then
// the handler usually responds with 404.
func PathID(r *http.Request, name string) (id int64, found bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	return id, err == nil && id > 0
}

// UniqueIDs reads positive numbers from submitted form values (e.g. the field
// "order" of a drag & drop request): surrounding spaces are trimmed, invalid
// values and duplicates are dropped, and at most maxCount IDs are kept so a
// forged request cannot send millions. The result is never nil. IDs of records
// that do not exist are left in – the caller's store simply finds no row for them.
func UniqueIDs(values []string, maxCount int) []int64 {
	uniqueIDs := make([]int64, 0, min(len(values), maxCount))
	for _, value := range values {
		if len(uniqueIDs) >= maxCount {
			break
		}
		id, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		if err != nil || id <= 0 || slices.Contains(uniqueIDs, id) {
			continue
		}
		uniqueIDs = append(uniqueIDs, id)
	}
	return uniqueIDs
}

// maxPageNumber caps page numbers: ?page=9223372036854775807 would otherwise
// overflow in Offset into a negative OFFSET and a 500.
const maxPageNumber = 1_000_000

// PageNumber reads the page number from the field "page" (URL or form);
// missing or invalid values yield page 1, huge values are capped at maxPageNumber.
func PageNumber(r *http.Request) int {
	return parsePageNumber(r.FormValue("page"))
}

// PageNumberFrom reads the page number from the field "page" of values with the same rules
// as PageNumber – for handlers that read their filter from the address on purpose
// (r.URL.Query(), also for POST and DELETE, whose form carries other fields).
func PageNumberFrom(values url.Values) int {
	return parsePageNumber(values.Get("page"))
}

// parsePageNumber turns the text of the field "page" into a page number (see PageNumber).
func parsePageNumber(value string) int {
	page, _ := strconv.Atoi(value)
	return min(max(page, 1), maxPageNumber)
}

// Pagination describes paging in a list. The addresses are empty
// if there is no previous or next page. The template fragment "pagination"
// (partials/pagination.html) shows it below the list.
type Pagination struct {
	Page        int
	Pages       int
	PreviousURL string
	NextURL     string
	// HTMXTarget is the CSS selector of the results element (e.g. "#news-results") the paging
	// links load into via HTMX; empty means plain links. Set only in templates with the
	// helper paginationInto, so the element ID stays next to the element it names.
	HTMXTarget string
}

// paginationInto returns a copy of pagination whose links load into the results
// element htmxTarget (template helper, see Pagination.HTMXTarget).
func paginationInto(pagination Pagination, htmxTarget string) Pagination {
	pagination.HTMXTarget = htmxTarget
	return pagination
}

// NewPagination calculates the page count and paging addresses. pageURL builds the
// address of a page (incl. the search and filter parameters of the area).
func NewPagination(page, total, perPage int, pageURL func(page int) string) Pagination {
	pagination := Pagination{Page: page, Pages: max((total+perPage-1)/perPage, 1)}
	if page > 1 {
		pagination.PreviousURL = pageURL(page - 1)
	}
	if page < pagination.Pages {
		pagination.NextURL = pageURL(page + 1)
	}
	return pagination
}

// ListURL builds the address of a list page: path with the filter parameters that have a
// value and "page" from page 2 on – without parameters no "?" at all, so the first page
// without filter keeps its plain address. Example:
// web.ListURL("/management/news", url.Values{"q": {query}, "status": {status}}, page).
func ListURL(path string, filter url.Values, page int) string {
	query := ListQuery(filter, page)
	if query == "" {
		return path
	}
	return path + "?" + query
}

// ListQuery returns the encoded parameters of ListURL without path and "?" ("" without
// parameters) – for links that carry the filter of a list to another address.
func ListQuery(filter url.Values, page int) string {
	parameters := url.Values{}
	for name, values := range filter {
		for _, value := range values {
			if value != "" {
				parameters.Add(name, value)
			}
		}
	}
	if page > 1 {
		parameters.Set("page", strconv.Itoa(page))
	}
	return parameters.Encode()
}

// Offset returns how many entries are skipped before the page.
func Offset(page, perPage int) int {
	return (page - 1) * perPage
}

// ---------- Numbers in forms ----------

// ParseFormNumber reads a whole number from a form field; nil for empty
// or invalid values (the validation of the input then reports the error).
func ParseFormNumber(value string) *int {
	number, err := strconv.Atoi(value)
	if err != nil {
		return nil
	}
	return &number
}

// maxEuroDigits limits the whole euros ParseEuroCents reads, so the cents never overflow;
// the validation of the input decides the real range.
const maxEuroDigits = 7

// ParseEuroCents reads an amount in euros from a form field into cents: "25", "25,5",
// "25,50" and "25.50" (comma or dot as decimal separator, whatever the display setting),
// with spaces and a euro sign around it. At most two decimal places; negative amounts,
// thousands separators ("1.000,00") and anything else are invalid (isValid false).
// An empty value is not handled here – the caller decides what it means.
func ParseEuroCents(value string) (cents int, isValid bool) {
	// 1. Strip spaces and the currency sign around the number
	value = strings.TrimSpace(value)
	value = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(value, "\u20ac"), "\u20ac"))

	// 2. Split into euros and cents; only one separator is allowed
	euros, fraction, hasFraction := strings.Cut(strings.Replace(value, ",", ".", 1), ".")
	if euros == "" || len(euros) > maxEuroDigits || len(fraction) > 2 || (hasFraction && fraction == "") {
		return 0, false
	}
	if !isDigitsOnly(euros) || !isDigitsOnly(fraction) {
		return 0, false
	}
	for len(fraction) < 2 {
		fraction += "0"
	}

	// 3. Combine (both parts consist of digits only, so Atoi cannot fail)
	euroNumber, _ := strconv.Atoi(euros)
	centNumber, _ := strconv.Atoi(fraction)
	return euroNumber*100 + centNumber, true
}

// isDigitsOnly reports whether text consists of ASCII digits only (true for "").
func isDigitsOnly(text string) bool {
	for _, character := range text {
		if character < '0' || character > '9' {
			return false
		}
	}
	return true
}

// ---------- Date and time in forms ----------

// DateTimeLocalLayout is the format of <input type="datetime-local"> (local time, without time zone).
const DateTimeLocalLayout = "2006-01-02T15:04"

// ParseDateTimeLocal reads the value of a datetime-local field in the time zone
// location; nil for empty or invalid values.
func ParseDateTimeLocal(value string, location *time.Location) *time.Time {
	moment, err := time.ParseInLocation(DateTimeLocalLayout, value, location)
	if err != nil {
		return nil
	}
	return &moment
}

// FormatDateTimeLocal returns the value for a datetime-local field in the time zone location.
func FormatDateTimeLocal(moment time.Time, location *time.Location) string {
	return moment.In(location).Format(DateTimeLocalLayout)
}

// ---------- Addresses ----------

// EventURL is the public address of an event (/events/{id}) – shared by internal/events and
// internal/payments, which return there after registering, withdrawing and paying.
func EventURL(eventID int64) string { return "/events/" + strconv.FormatInt(eventID, 10) }
