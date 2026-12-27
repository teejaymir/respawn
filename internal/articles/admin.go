// HTTP: administration of the articles in the admin area.

package articles

import (
	"errors"
	"fmt"
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/media"
	"respawn/internal/messages"
	"respawn/internal/revisions"
	"respawn/web"
)

// listArticles (GET /admin/articles) shows all articles incl. drafts.
func (h *Handler) listArticles(w http.ResponseWriter, r *http.Request) {
	articles, err := h.service.List(r.Context())
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.AdminPage(w, r, http.StatusOK, "admin_articles", messages.Text("articles.admin_title"), "articles", articles)
}

// formData feeds the article form (fragment admin_article_form).
type formData struct {
	IsNew     bool
	Article   Article // saved article (empty when IsNew)
	Values    Input
	Errors    map[string]string
	Editor    web.MarkdownEditor
	CanDelete bool
	// FormVersion is the state of the article the form was loaded with (web.FormatFormVersion); "" when IsNew
	FormVersion string
}

// newFormData builds the form data incl. the Markdown editor.
func (h *Handler) newFormData(r *http.Request, article *Article, values Input, fieldErrors map[string]string) formData {
	currentUser := auth.CurrentUserFrom(r.Context())
	data := formData{IsNew: article == nil, Values: values, Errors: fieldErrors}
	data.Editor = web.NewMarkdownEditor("article-body", "body", values.Body, "/admin/articles/preview",
		"/admin/media", currentUser.Can(media.PermUpload))
	if article != nil {
		data.Article = *article
		data.FormVersion = web.FormatFormVersion(article.UpdatedAt)
		data.CanDelete = currentUser.Can(PermDelete)
	}
	return data
}

// readArticleForm reads the article form.
func readArticleForm(r *http.Request) Input {
	input := Input{
		Title:       r.PostFormValue("title"),
		Slug:        r.PostFormValue("slug"),
		Body:        r.PostFormValue("body"),
		IsPublished: r.PostFormValue("status") == "published",
		Placement:   r.PostFormValue("placement"),
	}
	input.Normalize()
	return input
}

// inputFromArticle copies a saved article into the form.
func inputFromArticle(article Article) Input {
	return Input{Title: article.Title, Slug: article.Slug, Body: article.Body, IsPublished: article.IsPublished, Placement: article.Placement}
}

// renderFormWithErrors shows the form with errors (web.InvalidForm). It keeps the submitted state of
// the article: with the current one the next attempt would overwrite what somebody saved meanwhile.
func (h *Handler) renderFormWithErrors(w http.ResponseWriter, r *http.Request, data formData) {
	data.FormVersion = web.FormatFormVersion(web.ReadFormVersion(r))
	h.render.InvalidForm(w, r, "admin_article_form", data, func(status int) {
		title := messages.Text("articles.create_title")
		if !data.IsNew {
			title = data.Article.Title
		}
		h.render.AdminPage(w, r, status, "admin_article_edit", title, "articles", data)
	})
}

// showNewForm (GET /admin/articles/new) shows the empty form; new articles start as a draft.
func (h *Handler) showNewForm(w http.ResponseWriter, r *http.Request) {
	h.render.AdminPage(w, r, http.StatusOK, "admin_article_edit", messages.Text("articles.create_title"), "articles", h.newFormData(r, nil, Input{}, nil))
}

// createArticle (POST /admin/articles) creates an article and opens it in the editor.
func (h *Handler) createArticle(w http.ResponseWriter, r *http.Request) {
	input := readArticleForm(r)
	article, err := h.service.Create(r.Context(), auth.CurrentUserFrom(r.Context()), input)
	var fieldErrors web.FieldErrors
	if errors.As(err, &fieldErrors) {
		h.renderFormWithErrors(w, r, h.newFormData(r, nil, input, fieldErrors))
		return
	}
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.TextWith("articles.created", input.Title))
	web.Redirect(w, r, editURL(article.ID))
}

// loadArticle loads the article from the path; on errors the response is already written.
func (h *Handler) loadArticle(w http.ResponseWriter, r *http.Request) (Article, bool) {
	return web.LoadByPathID(h.render, w, r, "id", errArticleNotFound, h.service.Get)
}

// showEditForm (GET /admin/articles/{id}) shows the editor for an article.
func (h *Handler) showEditForm(w http.ResponseWriter, r *http.Request) {
	article, found := h.loadArticle(w, r)
	if !found {
		return
	}
	h.render.AdminPage(w, r, http.StatusOK, "admin_article_edit", article.Title, "articles", h.newFormData(r, &article, inputFromArticle(article), nil))
}

// updateArticle (POST /admin/articles/{id}) saves an article. With HTMX
// the form is replaced and a message about the status change is shown. If somebody has
// saved the article since the form was loaded, nothing is saved and 409 asks to reload
// (with HTMX as a toast, the form stays).
func (h *Handler) updateArticle(w http.ResponseWriter, r *http.Request) {
	article, found := h.loadArticle(w, r)
	if !found {
		return
	}
	// 1. Save; the editor shows invalid input again
	input := readArticleForm(r)
	updatedArticle, wasPublished, err := h.service.Update(r.Context(), auth.CurrentUserFrom(r.Context()), article.ID, web.ReadFormVersion(r), input)
	var fieldErrors web.FieldErrors
	if errors.As(err, &fieldErrors) {
		h.renderFormWithErrors(w, r, h.newFormData(r, &article, input, fieldErrors))
		return
	}
	if err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errArticleNotFound))
		return
	}

	// 2. Response with a message depending on the status change
	message := messages.Text("articles.saved")
	switch {
	case updatedArticle.IsPublished && !wasPublished:
		message = messages.TextWith("articles.published", updatedArticle.URL())
	case !updatedArticle.IsPublished && wasPublished:
		message = messages.Text("articles.unpublished")
	}
	if !web.IsHTMX(r) {
		web.SetFlash(w, web.KindSuccess, message)
		http.Redirect(w, r, editURL(article.ID), http.StatusSeeOther)
		return
	}
	web.Toast(w, web.KindSuccess, message)
	web.Trigger(w, revisions.ChangedEvent, true) // reload the version list in the editor
	h.render.Partial(w, http.StatusOK, "admin_article_form", h.newFormData(r, &updatedArticle, inputFromArticle(updatedArticle), nil))
}

// deleteArticle (DELETE /admin/articles/{id}) deletes an article including its
// versions; its images stay in the media library, the usage record is removed.
func (h *Handler) deleteArticle(w http.ResponseWriter, r *http.Request) {
	article, found := h.loadArticle(w, r)
	if !found {
		return
	}
	if err := h.service.Delete(r.Context(), article.ID); err != nil && !errors.Is(err, ErrNotFound) {
		h.render.Fail(w, r, err)
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.TextWith("articles.deleted", article.Title))
	web.Redirect(w, r, "/admin/articles")
}

// ---------- Order ----------

// maxReorderCount caps the number of IDs a reorder request may name – far more
// articles than any site has, but it keeps a forged request from sending millions.
const maxReorderCount = 500

// saveOrder (POST /admin/articles/order, articles.edit) saves the order set via
// drag & drop (field "order" = article IDs in the new sequence). Answers with the
// newly rendered list (fragment articles_admin_list), which app.js inserts; the
// toast comes from app.js as well, because the request is a plain fetch.
func (h *Handler) saveOrder(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	if err := h.service.Reorder(r.Context(), web.UniqueIDs(r.PostForm["order"], maxReorderCount)); err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.renderArticleList(w, r)
}

// moveArticle (POST /admin/articles/{id}/move?direction=up|down, articles.edit)
// moves an article by one position – the alternative to drag & drop, usable via
// keyboard and without JavaScript. HTMX gets the newly rendered list, a plain
// form submit a redirect back to the list. Unknown article: 404.
func (h *Handler) moveArticle(w http.ResponseWriter, r *http.Request) {
	article, found := h.loadArticle(w, r)
	if !found {
		return
	}
	direction := 1
	if r.URL.Query().Get("direction") == "up" {
		direction = -1
	}
	if err := h.service.Move(r.Context(), article.ID, direction); err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errArticleNotFound)) // 404: deleted in the meantime
		return
	}
	if !web.IsPartial(r) {
		web.Redirect(w, r, "/admin/articles")
		return
	}
	h.renderArticleList(w, r)
}

// renderArticleList answers with the fragment articles_admin_list (all articles
// in their current order).
func (h *Handler) renderArticleList(w http.ResponseWriter, r *http.Request) {
	articles, err := h.service.List(r.Context())
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.Partial(w, http.StatusOK, "articles_admin_list", articles)
}

// ---------- Helper functions ----------

// editURL is the address of the editor of an article (also the target in the
// usage record of the media library).
func editURL(articleID int64) string { return fmt.Sprintf("/admin/articles/%d", articleID) }
