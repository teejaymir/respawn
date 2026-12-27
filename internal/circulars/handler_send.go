// HTTP: sending a circular mail – the confirmation page with the recipients, sending
// immediately, planning for later and cancelling the planning. Nothing goes out without the
// confirmation, and a GET never changes anything.

package circulars

import (
	"net/http"
	"strconv"
	"time"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// Values of the form field "timing" of the confirmation page.
const (
	timingNow      = "now"       // send immediately
	timingAt       = "at"        // plan for the time of the field "scheduled_at"
	timingWithNews = "with_news" // plan for the time of the news post the mail was made from
)

// Messages of errors of sending and planning.
var (
	errChangedMeanwhile   = &web.UserError{Status: http.StatusConflict, Message: messages.Text("circulars.changed_meanwhile")}
	errSenderNotPermitted = &web.UserError{Status: http.StatusForbidden, Message: messages.Text("circulars.sender_not_permitted")}
	errNobodyReachable    = &web.UserError{Message: messages.Text("circulars.nobody_reachable")}
	errTooManyRecipients  = &web.UserError{Message: messages.TextWith("circulars.too_many_recipients", maxRecipients)}
	errTimingInvalid      = &web.UserError{Message: messages.Text("circulars.timing_invalid")}
	errScheduleTime       = &web.UserError{Message: messages.Text("circulars.schedule_time_invalid")}
	errNoSources          = &web.UserError{Message: messages.Text("circulars.no_sources")}
	errNotScheduled       = &web.UserError{Status: http.StatusConflict, Message: messages.Text("circulars.not_scheduled")}
)

// ---------- Confirmation page ----------

// sendData feeds the confirmation page (management_circular_send).
type sendData struct {
	DeliveryState   // what keeps the mail from going out right now
	Circular        CircularMail
	Sources         sourcesData // read-only
	Check           SendCheck
	MaxRecipients   int
	IsImpersonating bool
	// ScheduleMinimum and ScheduleMaximum limit the field for the planned time
	// (datetime-local values).
	ScheduleMinimum string
	ScheduleMaximum string
	News            *SourceNews // the news post the mail was made from, if there is one
}

// CanSendNow reports whether sending immediately can work right now.
func (data sendData) CanSendNow() bool {
	return !data.IsMailServerOff && !data.IsPublicURLMissing && data.Check.Reachable > 0 && data.CanSchedule()
}

// CanSchedule reports whether the mail can be planned. Whether it could go out today does not
// matter.
func (data sendData) CanSchedule() bool {
	return !data.IsImpersonating && len(data.Sources.Sources) > 0 && !data.Check.IsTooLarge()
}

// CanScheduleWithNews reports whether the mail can be planned with its news post, which then is
// the suggestion of the page.
func (data sendData) CanScheduleWithNews() bool {
	return data.CanSchedule() && data.News != nil && data.News.IsScheduled()
}

// showSendPage (GET /management/circulars/{id}/send, circulars.send) shows who the draft would
// reach right now, who gets nothing and why, and what stands in the way of sending or planning.
// It changes nothing. A scheduled or sent circular mail answers 409.
func (h *Handler) showSendPage(w http.ResponseWriter, r *http.Request) {
	circular, found := h.loadCircular(w, r)
	if !found {
		return
	}
	if !circular.IsDraft() {
		h.render.Fail(w, r, errNotEditable)
		return
	}
	currentUser := auth.CurrentUserFrom(r.Context())
	sources, err := h.loadSources(r, circular)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	sources.CanEdit = false
	check, err := h.service.CheckRecipients(r.Context(), circular.ID)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	sourceNews, err := h.service.LoadSourceNews(r.Context(), currentUser, circular)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	now := time.Now()
	data := sendData{News: sourceNews, Circular: circular, Sources: sources, Check: check, MaxRecipients: maxRecipients,
		DeliveryState:   h.service.DeliveryState(),
		IsImpersonating: currentUser.IsImpersonating(),
		ScheduleMinimum: web.FormatDateTimeLocal(now, h.location),
		ScheduleMaximum: web.FormatDateTimeLocal(now.Add(maxScheduleAhead), h.location)}
	h.render.ManagementPage(w, r, http.StatusOK, "management_circular_send", messages.Text("circulars.send_title"), areaMenuItem, data)
}

// ---------- Sending and planning ----------

// sendCircular (POST /management/circulars/{id}/send, circulars.send; fields edit_count and
// timing) is the confirmation: timing=now sends the draft immediately and leads to its report,
// timing=at plans it for the local time in scheduled_at, timing=with_news for the time of its
// news post. Errors: 403 (while impersonating, or the account lost the permission during the
// request), 409 (not a draft any more, or changed since the confirmation page), 422 (unknown
// timing, too many recipients; now: nobody reachable; planning: no recipient source; at: time
// missing, past or more than a year away; with_news: no news post that is still scheduled), 503
// (now only: mail server off, no public address).
func (h *Handler) sendCircular(w http.ResponseWriter, r *http.Request) {
	currentUser := auth.CurrentUserFrom(r.Context())
	if currentUser.IsImpersonating() {
		h.render.Fail(w, r, errImpersonating)
		return
	}
	circular, found := h.loadCircular(w, r)
	if !found {
		return
	}

	// Still the draft the sender confirmed? (checked again under the lock)
	editCount, err := strconv.Atoi(r.PostFormValue("edit_count"))
	switch {
	case !circular.IsDraft():
		h.render.Fail(w, r, errNotEditable)
		return
	case err != nil || editCount != circular.EditCount:
		h.render.Fail(w, r, errChangedMeanwhile)
		return
	}

	switch r.PostFormValue("timing") {
	case timingNow:
		h.sendNow(w, r, circular.ID, editCount, currentUser)
	case timingAt:
		h.scheduleSending(w, r, circular.ID, editCount, currentUser)
	case timingWithNews:
		h.scheduleWithNews(w, r, circular.ID, editCount, currentUser)
	default:
		h.render.Fail(w, r, errTimingInvalid)
	}
}

// sendNow sends the confirmed draft immediately; it needs the mail server and the public
// address (503).
func (h *Handler) sendNow(w http.ResponseWriter, r *http.Request, circularID int64, editCount int, sender *auth.CurrentUser) {
	queuedCount, err := h.service.SendNow(r.Context(), sender, circularID, editCount)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.log.Info("circular mail sent", append(sender.LogAttributes(), "circular_id", circularID, "mails", queuedCount)...)
	web.SetFlash(w, web.KindSuccess, messages.TextWith("circulars.sending", queuedCount))
	web.Redirect(w, r, circularURL(circularID))
}

// scheduleSending plans the confirmed draft for the time of the field scheduled_at. The mail
// server may be off today: the mail waits for it.
func (h *Handler) scheduleSending(w http.ResponseWriter, r *http.Request, circularID int64, editCount int, sender *auth.CurrentUser) {
	moment := web.ParseDateTimeLocal(r.PostFormValue("scheduled_at"), h.location)
	if moment == nil {
		h.render.Fail(w, r, errScheduleTime)
		return
	}
	if err := h.service.Schedule(r.Context(), sender, circularID, editCount, *moment); err != nil {
		h.fail(w, r, err)
		return
	}
	h.log.Info("circular mail scheduled", append(sender.LogAttributes(), "circular_id", circularID,
		"scheduled_at", moment.Format(time.RFC3339))...)
	web.SetFlash(w, web.KindSuccess, messages.TextWith("circulars.scheduled", web.FormatDateTime(*moment, h.location)))
	web.Redirect(w, r, circularURL(circularID))
}

// scheduleWithNews plans the confirmed draft to go out when its news post appears.
func (h *Handler) scheduleWithNews(w http.ResponseWriter, r *http.Request, circularID int64, editCount int, sender *auth.CurrentUser) {
	if err := h.service.ScheduleWithNews(r.Context(), sender, circularID, editCount); err != nil {
		h.fail(w, r, err)
		return
	}
	h.log.Info("circular mail scheduled with its news", append(sender.LogAttributes(), "circular_id", circularID)...)
	web.SetFlash(w, web.KindSuccess, messages.Text("circulars.scheduled_with_news"))
	web.Redirect(w, r, circularURL(circularID))
}

// unscheduleCircular (POST /management/circulars/{id}/unschedule, circulars.send) cancels the
// planning and leads back to the draft. A circular mail that is not planned (any more) answers
// 409.
func (h *Handler) unscheduleCircular(w http.ResponseWriter, r *http.Request) {
	circular, found := h.loadCircular(w, r)
	if !found {
		return
	}
	if err := h.service.Unschedule(r.Context(), circular.ID); err != nil {
		h.fail(w, r, err)
		return
	}
	h.log.Info("circular mail planning cancelled",
		append(auth.CurrentUserFrom(r.Context()).LogAttributes(), "circular_id", circular.ID)...)
	web.SetFlash(w, web.KindSuccess, messages.Text("circulars.unscheduled"))
	web.Redirect(w, r, circularURL(circular.ID))
}
