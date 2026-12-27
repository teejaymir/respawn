// The page "Clan-Anmeldung": the payer builds the list of the people to pay for,
// sees the sum and goes on to PayPal. The page only edits the list in the form – nothing is saved
// and nothing is trusted: the button to PayPal sends the list to POST /events/{id}/payment, which
// resolves and checks everybody again (Service.Start).

package payments

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// ---------- The list ----------

// othersPeople is the list the form carries: the other people by nickname and whether the
// payer pays their own entry fee, too.
type othersPeople struct {
	Nicknames      []string
	IsSelfIncluded bool
}

// count returns how many people the payment is for.
func (people othersPeople) count() int {
	if people.IsSelfIncluded {
		return len(people.Nicknames) + 1
	}
	return len(people.Nicknames)
}

// isFull reports whether no further person fits into one payment.
func (people othersPeople) isFull() bool {
	return people.count() >= maxSharesPerPayment
}

// containsNickname reports whether the list has the nickname (ignoring case).
func (people othersPeople) containsNickname(nickname string) bool {
	return slices.ContainsFunc(people.Nicknames, func(listed string) bool { return strings.EqualFold(listed, nickname) })
}

// withoutNickname returns the list without the nickname (ignoring case).
func (people othersPeople) withoutNickname(nickname string) othersPeople {
	people.Nicknames = slices.DeleteFunc(slices.Clone(people.Nicknames),
		func(listed string) bool { return strings.EqualFold(listed, nickname) })
	return people
}

// readOthersPeople reads the list from the form: the repeated "nickname" values (normalised, each
// cut to the longest nickname, at most maxSharesPerPayment kept) and "is_self_included" – the
// form sends a hidden "false" before the checkbox's "true", so the last value counts.
// isTooLong reports a body with more values than MaxNicknamesRead or more people than fit.
func readOthersPeople(form map[string][]string) (people othersPeople, isTooLong bool) {
	typedNicknames := form["nickname"]
	if len(typedNicknames) > MaxNicknamesRead {
		typedNicknames, isTooLong = typedNicknames[:MaxNicknamesRead], true
	}
	cutNicknames := make([]string, len(typedNicknames))
	for i, typedNickname := range typedNicknames {
		cutNicknames[i] = web.TruncateRunes(strings.TrimSpace(typedNickname), maxNicknameLength)
	}
	people.Nicknames = normalizeNicknames(cutNicknames)
	selfValues := form["is_self_included"]
	people.IsSelfIncluded = len(selfValues) > 0 && selfValues[len(selfValues)-1] == "true"
	if len(people.Nicknames) > maxSharesPerPayment {
		people.Nicknames, isTooLong = people.Nicknames[:maxSharesPerPayment], true
	}
	return people, isTooLong
}

// addCheckedRecipient adds the person of a check to the list and returns the notice that
// explains why not, "" when it was added. The notice never says why somebody cannot be paid for.
func addCheckedRecipient(people othersPeople, check RecipientCheck) (othersPeople, string) {
	switch {
	case check.IsSelf && check.IsPayable:
		return people, messages.Text("payments.others_is_self")
	case !check.IsPayable:
		return people, messages.Text("payments.others_not_payable")
	case people.containsNickname(check.Nickname):
		return people, messages.Text("payments.others_already_listed")
	}
	people.Nicknames = append(people.Nicknames, check.Nickname)
	return people, ""
}

// ---------- Page ----------

// othersPageData is the data of the page and of its fragment.
type othersPageData struct {
	EventID       int64
	EventName     string
	StartsAt      time.Time
	EndsAt        time.Time
	EntryFeeCents int
	FreeSeats     int
	// IsOwnEntryPayable offers the checkbox for the payer's own entry fee.
	IsOwnEntryPayable bool
	IsSelfIncluded    bool
	Nicknames         []string // the other people, as stored
	PeopleCount       int      // including the payer when IsSelfIncluded
	MaxPeople         int
	TotalCents        int // PeopleCount × EntryFeeCents, never from the form
	// IsOverFreeSeats warns that there are fewer free seats than people; Start decides.
	IsOverFreeSeats bool
	// Notice is the explanation after the last action; "" = none. It is always an error.
	Notice string
}

// newOthersPageData builds the data of the page from the facts and the list.
func newOthersPageData(facts OthersFacts, people othersPeople, notice string) othersPageData {
	if !facts.IsOwnEntryPayable {
		people.IsSelfIncluded = false
	}
	return othersPageData{EventID: facts.EventID, EventName: facts.EventName, StartsAt: facts.StartsAt, EndsAt: facts.EndsAt,
		EntryFeeCents: facts.EntryFeeCents, FreeSeats: facts.FreeSeats, IsOwnEntryPayable: facts.IsOwnEntryPayable,
		IsSelfIncluded: people.IsSelfIncluded, Nicknames: people.Nicknames, PeopleCount: people.count(),
		MaxPeople: maxSharesPerPayment, TotalCents: people.count() * facts.EntryFeeCents,
		IsOverFreeSeats: people.count() > facts.FreeSeats, Notice: notice}
}

// loadOthersFacts reads the facts of the page for the request. When the event cannot be paid for
// online, it answers the request itself (a redirect to the event page with the reason as flash,
// 404 for an unknown event, 403 while impersonating) and returns isDone true.
func (h *Handler) loadOthersFacts(w http.ResponseWriter, r *http.Request) (facts OthersFacts, isDone bool) {
	currentUser := auth.CurrentUserFrom(r.Context())
	if currentUser.IsImpersonating() {
		h.render.Fail(w, r, &web.UserError{Status: http.StatusForbidden, Message: messages.Text("payments.impersonating")})
		return OthersFacts{}, true
	}
	eventID, found := web.PathID(r, "id")
	if !found {
		h.render.Fail(w, r, web.ErrEventNotFound)
		return OthersFacts{}, true
	}
	facts, err := h.service.LoadOthersFacts(r.Context(), eventID, currentUser.ID, currentUser.Nickname)
	if err != nil {
		userError := startErrorMessage(err)
		switch {
		case userError == nil:
			h.render.Fail(w, r, err)
		case userError.Status == http.StatusNotFound:
			h.render.Fail(w, r, userError)
		default:
			web.SetFlash(w, web.KindError, userError.Message)
			http.Redirect(w, r, web.EventURL(eventID), http.StatusSeeOther)
		}
		return OthersFacts{}, true
	}
	return facts, false
}

// showOthers (GET /events/{id}/payment/others, login required) shows the page with an empty
// list; the payer's own entry fee is ticked when it can be paid. Only reads. Errors: see
// loadOthersFacts.
func (h *Handler) showOthers(w http.ResponseWriter, r *http.Request) {
	facts, isDone := h.loadOthersFacts(w, r)
	if isDone {
		return
	}
	h.renderOthers(w, r, http.StatusOK, newOthersPageData(facts, othersPeople{IsSelfIncluded: true}, ""))
}

// editOthers (POST /events/{id}/payment/others, login required) updates the list of the form:
// it adds "new_nickname" (checked with Service.CheckRecipient, which counts against the hourly
// limit), removes "remove_nickname", or just redraws (the checkbox was switched). It changes
// nothing in the database. With HTMX the answer is the fragment of the list with status 200 –
// also for a notice, because HTMX does not swap 4xx; without HTMX it is the whole page, 422 with
// a notice. Errors of the event: see loadOthersFacts.
func (h *Handler) editOthers(w http.ResponseWriter, r *http.Request) {
	// 1. The event and the list in the form
	facts, isDone := h.loadOthersFacts(w, r)
	if isDone {
		return
	}
	_ = r.ParseForm() // an unreadable body leaves the list empty
	people, isTooLong := readOthersPeople(r.PostForm)
	notice := ""
	if isTooLong {
		notice = messages.TextWith("payments.too_many_people", maxSharesPerPayment)
	}
	if !facts.IsOwnEntryPayable {
		people.IsSelfIncluded = false
	}
	if people.IsSelfIncluded && len(people.Nicknames) >= maxSharesPerPayment {
		people.IsSelfIncluded, notice = false, messages.TextWith("payments.too_many_people", maxSharesPerPayment)
	}

	// 2. Remove or add one person
	if removedNickname := strings.TrimSpace(r.PostFormValue("remove_nickname")); removedNickname != "" {
		people = people.withoutNickname(removedNickname)
	} else if newNickname := strings.TrimSpace(r.PostFormValue("new_nickname")); newNickname != "" {
		people, notice = h.addNickname(r, facts.EventID, people, newNickname)
	}

	// 3. Draw again
	status := http.StatusOK
	if notice != "" && !web.IsPartial(r) {
		status = http.StatusUnprocessableEntity
	}
	h.renderOthers(w, r, status, newOthersPageData(facts, people, notice))
}

// addNickname checks the typed nickname and adds it; the returned notice is "" on success. A full
// list and a duplicate are answered before the lookup, so they do not use up the hourly limit.
func (h *Handler) addNickname(r *http.Request, eventID int64, people othersPeople, typedNickname string) (othersPeople, string) {
	switch {
	case people.isFull():
		return people, messages.TextWith("payments.too_many_people", maxSharesPerPayment)
	case people.containsNickname(typedNickname):
		return people, messages.Text("payments.others_already_listed")
	}
	check, err := h.service.CheckRecipient(r.Context(), eventID, auth.CurrentUserFrom(r.Context()).ID, typedNickname)
	if err != nil {
		if userError := startErrorMessage(err); userError != nil {
			return people, userError.Message
		}
		h.log.Error("checking a nickname for a payment failed", "event", eventID, "error", err)
		return people, messages.Text("payments.others_check_failed")
	}
	return addCheckedRecipient(people, check)
}

// renderOthers writes the fragment of the list for HTMX requests and the whole page otherwise.
func (h *Handler) renderOthers(w http.ResponseWriter, r *http.Request, status int, data othersPageData) {
	if web.IsPartial(r) {
		h.render.Partial(w, status, "payment_others", data)
		return
	}
	h.render.Page(w, r, status, "event_payment_others",
		web.PageData{Title: messages.Text("payments.others_title"), MenuItem: "events", Data: data})
}
