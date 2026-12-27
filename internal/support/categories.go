// HTTP: the category management (Verwaltung → Support → Kategorien, support.manage). Like the
// sponsor levels the whole management is one fragment (admin_support_categories_section):
// after every change HTMX replaces it completely, field errors appear in the form they
// come from. Only moving and dragging answer with just the table (admin_support_categories_list),
// so that what someone typed into "Kategorie anlegen" stays.

package support

import (
	"errors"
	"net/http"

	"respawn/internal/messages"
	"respawn/web"
)

// categoryListURL is the page of the category management.
const categoryListURL = "/management/support-categories"

// errCategoryMissing answers 404 for an unknown category in the management.
var errCategoryMissing = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("support.category_not_found")}

// categoryFormState holds inputs and errors of a category form shown again with errors.
type categoryFormState struct {
	Name        string
	Description string
	IsActive    bool
	Errors      map[string]string
}

// categoryPageData feeds the page management_support_categories and its fragment.
type categoryPageData struct {
	Categories       []Category
	NewCategory      categoryFormState // form "Kategorie anlegen"
	EditedCategoryID int64             // row with errors (0 = none)
	EditedCategory   categoryFormState
}

// ValuesFor returns the inputs for the row of a category: after an error what was
// entered, otherwise the saved values.
func (data categoryPageData) ValuesFor(category Category) categoryFormState {
	if category.ID == data.EditedCategoryID {
		return data.EditedCategory
	}
	return categoryFormState{Name: category.Name, Description: category.Description, IsActive: category.IsActive}
}

// readCategoryForm reads the form.
func readCategoryForm(r *http.Request) (CategoryInput, categoryFormState) {
	input := CategoryInput{
		Name:        r.PostFormValue("name"),
		Description: r.PostFormValue("description"),
		IsActive:    r.PostFormValue("is_active") != "",
	}
	input.Normalize()
	state := categoryFormState{Name: input.Name, Description: input.Description, IsActive: input.IsActive}
	return input, state
}

// renderCategories shows the category management: with HTMX only the fragment (always
// 200 – also on errors, HTMX does not swap 4xx), otherwise the whole page with status.
func (h *Handler) renderCategories(w http.ResponseWriter, r *http.Request, status int, data categoryPageData) {
	categories, err := h.service.ListCategories(r.Context())
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	data.Categories = categories
	if web.IsHTMX(r) {
		h.render.Partial(w, http.StatusOK, "admin_support_categories_section", data)
		return
	}
	h.render.ManagementPage(w, r, status, "management_support_categories", messages.Text("support.categories_title"), "support", data)
}

// renderCategoryList answers with only the table of the categories (fragment
// admin_support_categories_list) in their current order. Unlike renderCategories it does not
// depend on HTMX: dragging sends a plain fetch, and app.js inserts the answer.
func (h *Handler) renderCategoryList(w http.ResponseWriter, r *http.Request) {
	categories, err := h.service.ListCategories(r.Context())
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.Partial(w, http.StatusOK, "admin_support_categories_list", categoryPageData{Categories: categories})
}

// listCategories (GET /management/support-categories, support.manage) shows all categories with
// the number of their tickets, edit per row and "Kategorie anlegen".
func (h *Handler) listCategories(w http.ResponseWriter, r *http.Request) {
	h.renderCategories(w, r, http.StatusOK, categoryPageData{NewCategory: categoryFormState{IsActive: true}})
}

// createCategory (POST /management/support-categories, support.manage) creates a category at
// the end of the list. Success: with HTMX new fragment + toast, otherwise flash and back to the
// page. Field errors in the form "Kategorie anlegen" (HTMX 200, otherwise 422).
func (h *Handler) createCategory(w http.ResponseWriter, r *http.Request) {
	input, state := readCategoryForm(r)
	category, err := h.service.CreateCategory(r.Context(), input)
	var fieldErrors web.FieldErrors
	if errors.As(err, &fieldErrors) {
		state.Errors = fieldErrors
		h.renderCategories(w, r, http.StatusUnprocessableEntity, categoryPageData{NewCategory: state})
		return
	}
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.confirmCategoryChange(w, r, messages.TextWith("support.category_created", category.Name))
}

// updateCategory (POST /management/support-categories/{id}, support.manage) saves name,
// description and active/inactive – not the order. Success and errors as with createCategory,
// field errors in the row of the category; unknown category → 404.
func (h *Handler) updateCategory(w http.ResponseWriter, r *http.Request) {
	categoryID, found := web.PathID(r, "id")
	if !found {
		h.render.Fail(w, r, errCategoryMissing)
		return
	}
	input, state := readCategoryForm(r)
	category, err := h.service.UpdateCategory(r.Context(), categoryID, input)
	var fieldErrors web.FieldErrors
	if errors.As(err, &fieldErrors) {
		state.Errors = fieldErrors
		h.renderCategories(w, r, http.StatusUnprocessableEntity, categoryPageData{EditedCategoryID: categoryID, EditedCategory: state})
		return
	}
	if err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errCategoryMissing))
		return
	}
	h.confirmCategoryChange(w, r, messages.TextWith("support.category_saved", category.Name))
}

// deleteCategory (DELETE /management/support-categories/{id}, support.manage) deletes a
// category; its tickets remain without category. Empty response with toast – HTMX
// removes the row.
func (h *Handler) deleteCategory(w http.ResponseWriter, r *http.Request) {
	category, found := web.LoadByPathID(h.render, w, r, "id", errCategoryMissing, h.service.DeleteCategory)
	if !found {
		return
	}
	web.Toast(w, web.KindSuccess, messages.TextWith("support.category_deleted", category.Name))
	w.WriteHeader(http.StatusOK)
}

// ---------- Order ----------

// saveCategoryOrder (POST /management/support-categories/order, support.manage) saves the order
// set by dragging (field "order" = category IDs in the new sequence; unknown and repeated IDs are
// ignored, categories that are not named keep their relative place at the end). Answers with the
// newly rendered table (fragment admin_support_categories_list), which app.js inserts; the toast
// comes from app.js as well, because the request is a plain fetch.
func (h *Handler) saveCategoryOrder(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	if err := h.service.ReorderCategories(r.Context(), web.UniqueIDs(r.PostForm["order"], maxCategoryCount)); err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.renderCategoryList(w, r)
}

// moveCategory (POST /management/support-categories/{id}/move?direction=up|down, support.manage)
// moves a category by one place – the alternative to dragging, usable by keyboard and without
// JavaScript. HTMX gets the newly rendered table, a plain form submit a redirect back to the page.
// At the very top or bottom nothing changes; unknown category: 404.
func (h *Handler) moveCategory(w http.ResponseWriter, r *http.Request) {
	categoryID, found := web.PathID(r, "id")
	if !found {
		h.render.Fail(w, r, errCategoryMissing)
		return
	}
	direction := 1
	if r.URL.Query().Get("direction") == "up" {
		direction = -1
	}
	if err := h.service.MoveCategory(r.Context(), categoryID, direction); err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errCategoryMissing))
		return
	}
	if !web.IsPartial(r) {
		web.Redirect(w, r, categoryListURL)
		return
	}
	h.renderCategoryList(w, r)
}

// ---------- Answers ----------

// confirmCategoryChange reports a saved change: with HTMX toast and the freshly loaded
// fragment, otherwise flash and redirect to the page.
func (h *Handler) confirmCategoryChange(w http.ResponseWriter, r *http.Request, message string) {
	if web.IsHTMX(r) {
		web.Toast(w, web.KindSuccess, message)
		h.renderCategories(w, r, http.StatusOK, categoryPageData{NewCategory: categoryFormState{IsActive: true}})
		return
	}
	web.SetFlash(w, web.KindSuccess, message)
	web.Redirect(w, r, categoryListURL)
}
