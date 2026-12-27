// Administration of news in the management area: list, editor, delete.

package news

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"respawn/internal/auth"
	"respawn/internal/media"
	"respawn/internal/messages"
	"respawn/internal/revisions"
	"respawn/web"
)

// adminPerPage: entries per page in the administration list.
const adminPerPage = 25

// ---------- List ----------

// adminListData feeds the administration list (fragment admin_news_results).
type adminListData struct {
	Query  string
	Status string
	Posts  []Post
	Total  int
	web.Pagination
	CanCreate bool
	CanEdit   bool
	CanDelete bool
}

// listPosts (GET /management/news) shows all news incl. drafts with search and
// status filter; HTMX requests get only the result table.
func (h *Handler) listPosts(w http.ResponseWriter, r *http.Request) {
	// 1. Read the filter from the URL; an unknown status shows all news
	page := web.PageNumber(r)
	filter := Filter{Query: r.FormValue("q"), Status: r.FormValue("status"), Limit: adminPerPage, Offset: web.Offset(page, adminPerPage)}
	if !isKnownStatus(filter.Status) {
		filter.Status = ""
	}

	// 2. Load and pre-compute the rights for the actions
	posts, total, err := h.service.List(r.Context(), filter)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	currentUser := auth.CurrentUserFrom(r.Context())
	data := adminListData{
		Query: filter.Query, Status: filter.Status, Posts: posts, Total: total,
		Pagination: web.NewPagination(page, total, adminPerPage, func(pageNumber int) string {
			return adminListURL(filter.Query, filter.Status, pageNumber)
		}),
		CanCreate: currentUser.Can(PermCreate),
		CanEdit:   currentUser.Can(PermEdit),
		CanDelete: currentUser.Can(PermDelete),
	}

	// 3. With HTMX only the table
	if web.SelectPartial(w, r) {
		h.render.Partial(w, http.StatusOK, "admin_news_results", data)
		return
	}
	h.render.ManagementPage(w, r, http.StatusOK, "management_news", messages.Text("news.management_title"), "news", data)
}

// adminListURL builds the address of a result page incl. filters.
func adminListURL(query, status string, page int) string {
	return web.ListURL("/management/news", url.Values{"q": {query}, "status": {status}}, page)
}

// ---------- Editor ----------

// formData feeds the editor form (fragment admin_news_form).
type formData struct {
	IsNew     bool
	Post      Post // saved news post (empty when IsNew)
	Values    Input
	Errors    map[string]string
	Editor    web.MarkdownEditor // text field with toolbar and preview
	CanDelete bool
	// FormVersion is the state of the post the form was loaded with (web.FormatFormVersion); "" when IsNew
	FormVersion string

	// Field "Veröffentlichen am" (<input type="datetime-local">) in local time
	PublishAtValue   string
	PublishAtMinimum string
	TimeZoneName     string

	// AnnouncedAt is the formatted moment the post was announced ("" = not announced yet)
	AnnouncedAt string
}

// newFormData builds the form data incl. the Markdown editor. publishAtValue is
// the raw input from the form (shown again unchanged on errors); if it is
// empty, the scheduled time from values applies.
func (h *Handler) newFormData(r *http.Request, post *Post, values Input, publishAtValue string, fieldErrors map[string]string) formData {
	currentUser := auth.CurrentUserFrom(r.Context())
	data := formData{
		IsNew: post == nil, Values: values, Errors: fieldErrors,
		PublishAtValue:   publishAtValue,
		PublishAtMinimum: web.FormatDateTimeLocal(time.Now(), h.location),
		TimeZoneName:     h.location.String(),
	}
	data.Editor = web.NewMarkdownEditor("news-body", "body", values.Body, editorPreviewURL, editorUploadURL,
		currentUser.Can(media.PermUpload))
	data.Editor.IsRequired = true
	if data.Editor.UploadURL != "" {
		data.Editor.Note = messages.Text("news.editor_note")
	}
	if data.PublishAtValue == "" && values.Status == StatusScheduled && values.PublishAt != nil {
		data.PublishAtValue = web.FormatDateTimeLocal(*values.PublishAt, h.location)
	}
	if post != nil {
		data.Post = *post
		data.FormVersion = web.FormatFormVersion(post.UpdatedAt)
		data.CanDelete = currentUser.Can(PermDelete)
		data.AnnouncedAt = h.lookupAnnouncedAt(r.Context(), post.ID)
	}
	return data
}

// lookupAnnouncedAt returns the formatted moment a post was announced; "" when it was not or the
// lookup fails (logged only).
func (h *Handler) lookupAnnouncedAt(ctx context.Context, postID int64) string {
	moment, err := h.service.AnnouncedAt(ctx, postID)
	if err != nil {
		h.log.Error("look up news announcement failed", "news_id", postID, "error", err)
		return ""
	}
	if moment == nil {
		return ""
	}
	return web.FormatDateTime(*moment, h.location)
}

// readNewsForm reads the editor form. It returns the values and the
// raw input of the scheduled time (to show again on errors).
func (h *Handler) readNewsForm(r *http.Request) (Input, string) {
	input := Input{
		Title:             r.PostFormValue("title"),
		Body:              r.PostFormValue("body"),
		IsPinned:          r.PostFormValue("is_pinned") == "on",
		NotifiesOnPublish: r.PostFormValue("notifies_on_publish") == "on",
		Status:            r.PostFormValue("status"),
	}
	input.Normalize()
	if !isKnownStatus(input.Status) {
		input.Status = StatusDraft
	}
	publishAtValue := strings.TrimSpace(r.PostFormValue("publish_at"))
	if input.Status == StatusScheduled {
		input.PublishAt = web.ParseDateTimeLocal(publishAtValue, h.location)
	}
	return input, publishAtValue
}

// describeSaveResult formulates the message after saving – depending on
// how the status changed. previousStatus is empty for new news posts.
func (h *Handler) describeSaveResult(post Post, previousStatus string) string {
	switch post.Status() {
	case StatusScheduled:
		return messages.TextWith("news.scheduled", web.FormatDateTime(*post.PublishedAt, h.location))
	case StatusPublished:
		if previousStatus != StatusPublished {
			return messages.Text("news.published")
		}
	case StatusDraft:
		switch previousStatus {
		case "":
			return messages.Text("news.draft_saved")
		case StatusPublished:
			return messages.Text("news.unpublished")
		case StatusScheduled:
			return messages.Text("news.schedule_cancelled")
		}
	}
	return messages.Text("common.changes_saved")
}

// renderFormWithErrors shows the form with errors (web.InvalidForm). It keeps the submitted state of
// the post: with the current one the next attempt would overwrite what somebody saved meanwhile.
func (h *Handler) renderFormWithErrors(w http.ResponseWriter, r *http.Request, data formData) {
	data.FormVersion = web.FormatFormVersion(web.ReadFormVersion(r))
	h.render.InvalidForm(w, r, "admin_news_form", data, func(status int) {
		title := messages.Text("news.new_title")
		if !data.IsNew {
			title = data.Post.Title
		}
		h.render.ManagementPage(w, r, status, "management_news_edit", title, "news", data)
	})
}

// showNewForm (GET /management/news/new) shows the empty editor; new news posts start as a draft.
func (h *Handler) showNewForm(w http.ResponseWriter, r *http.Request) {
	h.render.ManagementPage(w, r, http.StatusOK, "management_news_edit", messages.Text("news.new_title"), "news", h.newFormData(r, nil, Input{Status: StatusDraft, NotifiesOnPublish: true}, "", nil))
}

// createPost (POST /management/news) creates a news post and opens it in the editor –
// or the list if the user may not edit.
func (h *Handler) createPost(w http.ResponseWriter, r *http.Request) {
	// 1. Save; the editor shows invalid input again
	input, publishAtValue := h.readNewsForm(r)
	currentUser := auth.CurrentUserFrom(r.Context())
	post, err := h.service.Create(r.Context(), currentUser, input)
	var fieldErrors web.FieldErrors
	if errors.As(err, &fieldErrors) {
		h.renderFormWithErrors(w, r, h.newFormData(r, nil, input, publishAtValue, fieldErrors))
		return
	}
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}

	// 2. Redirect
	web.SetFlash(w, web.KindSuccess, h.describeSaveResult(post, ""))
	if currentUser.Can(PermEdit) {
		web.Redirect(w, r, editURL(post.ID))
		return
	}
	web.Redirect(w, r, "/management/news")
}

// loadPost loads the news post from the path (incl. drafts and scheduled posts); on
// errors the response is already written.
func (h *Handler) loadPost(w http.ResponseWriter, r *http.Request) (Post, bool) {
	return web.LoadByPathID(h.render, w, r, "id", errPostNotFound, h.service.Get)
}

// showEditForm (GET /management/news/{id}) shows the editor for an existing news post.
func (h *Handler) showEditForm(w http.ResponseWriter, r *http.Request) {
	post, found := h.loadPost(w, r)
	if !found {
		return
	}
	h.render.ManagementPage(w, r, http.StatusOK, "management_news_edit", post.Title, "news", h.newFormData(r, &post, inputFromPost(post), "", nil))
}

// updatePost (POST /management/news/{id}) saves changes. With HTMX the
// form is replaced and a message about the status change is shown; without HTMX
// a redirect with flash follows. If somebody has saved the post since the form was
// loaded, nothing is saved and 409 asks to reload (with HTMX as a toast, the form stays).
func (h *Handler) updatePost(w http.ResponseWriter, r *http.Request) {
	post, found := h.loadPost(w, r)
	if !found {
		return
	}
	// 1. Save; the editor shows invalid input again
	input, publishAtValue := h.readNewsForm(r)
	updatedPost, previousStatus, err := h.service.Update(r.Context(), auth.CurrentUserFrom(r.Context()), post.ID, web.ReadFormVersion(r), input)
	var fieldErrors web.FieldErrors
	if errors.As(err, &fieldErrors) {
		h.renderFormWithErrors(w, r, h.newFormData(r, &post, input, publishAtValue, fieldErrors))
		return
	}
	if err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errPostNotFound))
		return
	}

	// 2. Response
	message := h.describeSaveResult(updatedPost, previousStatus)
	if !web.IsHTMX(r) {
		web.SetFlash(w, web.KindSuccess, message)
		http.Redirect(w, r, editURL(updatedPost.ID), http.StatusSeeOther)
		return
	}
	web.Toast(w, web.KindSuccess, message)
	web.Trigger(w, revisions.ChangedEvent, true) // reload the version list in the editor
	h.render.Partial(w, http.StatusOK, "admin_news_form", h.newFormData(r, &updatedPost, inputFromPost(updatedPost), "", nil))
}

// deletePost (DELETE /management/news/{id}) deletes a news post including versions; its
// images stay in the media library.
// From the editor (?from=editor) it goes back to the list; in the list
// only the row disappears.
func (h *Handler) deletePost(w http.ResponseWriter, r *http.Request) {
	post, found := h.loadPost(w, r)
	if !found {
		return
	}
	if err := h.service.Delete(r.Context(), post.ID); err != nil && !errors.Is(err, ErrNotFound) {
		h.render.Fail(w, r, err)
		return
	}

	message := messages.TextWith("news.deleted", post.Title)
	if r.URL.Query().Get("from") == "editor" {
		web.SetFlash(w, web.KindSuccess, message)
		web.Redirect(w, r, "/management/news")
		return
	}
	web.Toast(w, web.KindSuccess, message)
	w.WriteHeader(http.StatusOK)
}
