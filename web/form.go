// Forms: the answer to invalid input and the state a form was loaded with, which keeps a stale tab
// from overwriting what was saved since then.

package web

import (
	"net/http"
	"strconv"
	"time"

	"respawn/internal/messages"
)

// InvalidForm answers a form with invalid input: HTMX gets the fragment with status 200 (it does not
// swap 4xx), a plain request the whole page with 422 through showPage.
func (renderer *Renderer) InvalidForm(w http.ResponseWriter, r *http.Request, fragment string, data any, showPage func(status int)) {
	if IsHTMX(r) {
		renderer.Partial(w, http.StatusOK, fragment, data)
		return
	}
	showPage(http.StatusUnprocessableEntity)
}

// ---------- State of the loaded record ----------

// ErrFormOutdated answers 409 for a form whose record was saved by somebody else (or in another tab)
// after it was loaded. Nothing is saved; with HTMX the form stays as it is.
var ErrFormOutdated = &UserError{Status: http.StatusConflict, Message: messages.Text("common.form_outdated")}

// formVersionField is the hidden field with the state (fragment form_version).
const formVersionField = "form_version"

// maxFormVersion is the latest state ParseFormVersion accepts (end of the year 9999). PostgreSQL
// refuses times outside its range, so a forged number would otherwise end in a 500.
var maxFormVersion = time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC).UnixMicro()

// FormatFormVersion turns updated_at of a record into the state a form carries: microseconds since
// 1970 as text – exactly the precision of PostgreSQL, so that the value read back compares equal (a
// string, because JavaScript numbers are not exact for every 64-bit value). The zero time gives "".
func FormatFormVersion(updatedAt time.Time) string {
	if updatedAt.IsZero() {
		return ""
	}
	return strconv.FormatInt(updatedAt.UnixMicro(), 10)
}

// ParseFormVersion reads the state a form sent back. A missing, invalid or impossible value gives the
// zero time, which matches no record – the form then counts as outdated.
func ParseFormVersion(value string) time.Time {
	microseconds, err := strconv.ParseInt(value, 10, 64)
	if err != nil || microseconds <= 0 || microseconds > maxFormVersion {
		return time.Time{}
	}
	return time.UnixMicro(microseconds)
}

// ReadFormVersion reads the state from the field form_version of the request (see ParseFormVersion).
func ReadFormVersion(r *http.Request) time.Time {
	return ParseFormVersion(r.PostFormValue(formVersionField))
}
