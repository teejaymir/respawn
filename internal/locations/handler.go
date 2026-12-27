// HTTP: management of the locations in the management area (list, page, form,
// deletion). Seating plans and their editor are in seating_handler.go.

package locations

import (
	"errors"
	"fmt"
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// Messages of the location management.
var (
	errLocationNotFound = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("common.location_not_found")}
	errLocationInUse    = &web.UserError{Status: http.StatusConflict,
		Message: messages.Text("locations.in_use")}
)

// Handler serves the management of the locations and their seating plans (permission locations.manage).
type Handler struct {
	service *Service
	render  *web.Renderer
	guard   auth.Guard
}

// NewHandler creates the handler.
func NewHandler(service *Service, render *web.Renderer, guard auth.Guard) *Handler {
	return &Handler{service: service, render: render, guard: guard}
}

// Register registers the routes. All of them require management.access + locations.manage.
func (h *Handler) Register(mux web.Router) {
	requireManage := func(next http.HandlerFunc) http.HandlerFunc { return h.guard.RequireManagement(next, PermManage) }
	mux.HandleFunc("GET /management/locations", requireManage(h.listLocations))
	mux.HandleFunc("GET /management/locations/new", requireManage(h.showNewLocationForm))
	mux.HandleFunc("POST /management/locations", requireManage(h.createLocation))
	mux.HandleFunc("GET /management/locations/{id}", requireManage(h.showLocation))
	mux.HandleFunc("GET /management/locations/{id}/edit", requireManage(h.showEditLocationForm))
	mux.HandleFunc("POST /management/locations/{id}", requireManage(h.updateLocation))
	mux.HandleFunc("DELETE /management/locations/{id}", requireManage(h.deleteLocation))

	mux.HandleFunc("POST /management/locations/{id}/seating-plans", requireManage(h.createSeatingPlan))
	mux.HandleFunc("GET /management/locations/{id}/seating-plans/{planID}", requireManage(h.showSeatingPlanEditor))
	mux.HandleFunc("POST /management/locations/{id}/seating-plans/{planID}", requireManage(h.saveSeatingPlan))
	mux.HandleFunc("DELETE /management/locations/{id}/seating-plans/{planID}", requireManage(h.deleteSeatingPlan))
}

// ---------- List ----------

// locationListData feeds the list of all locations (management_locations).
type locationListData struct {
	Locations []Location
}

// listLocations (GET /management/locations) shows all locations alphabetically with
// address and number of seating plans and events.
func (h *Handler) listLocations(w http.ResponseWriter, r *http.Request) {
	allLocations, err := h.service.ListLocations(r.Context())
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.ManagementPage(w, r, http.StatusOK, "management_locations", messages.Text("locations.admin_title"), "locations", locationListData{Locations: allLocations})
}

// ---------- Page of a location ----------

// locationPageData feeds the page of a location (management_location).
type locationPageData struct {
	Location           Location
	SeatingPlans       []SeatingPlan       // alphabetical, without fields
	NewSeatingPlanForm seatingPlanFormData // form "Sitzplan anlegen"
	Events             []EventReference    // events at this location, latest start first
}

// loadLocation loads the location from the path; on errors the response is
// already written.
func (h *Handler) loadLocation(w http.ResponseWriter, r *http.Request) (Location, bool) {
	return web.LoadByPathID(h.render, w, r, "id", errLocationNotFound, h.service.GetLocation)
}

// showLocation (GET /management/locations/{id}) shows the page of a location:
// address (change only via "Bearbeiten"), seating plans including the form "Sitzplan
// anlegen", the events at this location and deletion.
func (h *Handler) showLocation(w http.ResponseWriter, r *http.Request) {
	location, found := h.loadLocation(w, r)
	if !found {
		return
	}
	h.renderLocationPage(w, r, http.StatusOK, location, newSeatingPlanFormData(location.ID))
}

// renderLocationPage loads the seating plans and events of the location and renders its
// page – with the passed form "Sitzplan anlegen" (empty or with
// errors, if creating it failed without HTMX).
func (h *Handler) renderLocationPage(w http.ResponseWriter, r *http.Request, status int, location Location, newSeatingPlanForm seatingPlanFormData) {
	seatingPlans, err := h.service.ListSeatingPlans(r.Context(), location.ID)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	eventsAtLocation, err := h.service.ListEventsAtLocation(r.Context(), location.ID)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.ManagementPage(w, r, status, "management_location", location.Name, "locations", locationPageData{
		Location:           location,
		SeatingPlans:       seatingPlans,
		NewSeatingPlanForm: newSeatingPlanForm,
		Events:             eventsAtLocation,
	})
}

// ---------- Form ----------

// locationFormData feeds the form (fragment admin_location_form).
type locationFormData struct {
	IsNew    bool
	Location Location      // saved location (empty when IsNew)
	Values   LocationInput // details as entered
	Errors   map[string]string
	// FormVersion is the state of the location the form was loaded with (web.FormatFormVersion); empty when IsNew
	FormVersion string
}

// locationEditPageData feeds the page management_location_edit (only the form).
type locationEditPageData struct {
	Form locationFormData
}

// readLocationForm reads the fields name, street, postal_code, city and website_url
// (without spaces at the edges).
func readLocationForm(r *http.Request) LocationInput {
	input := LocationInput{
		Name:       r.PostFormValue("name"),
		Street:     r.PostFormValue("street"),
		PostalCode: r.PostFormValue("postal_code"),
		City:       r.PostFormValue("city"),
		WebsiteURL: r.PostFormValue("website_url"),
	}
	input.Normalize()
	return input
}

// renderFormWithErrors shows the form with errors: with HTMX only the
// fragment (always 200, since HTMX does not swap 4xx), otherwise the whole page with 422.
func (h *Handler) renderFormWithErrors(w http.ResponseWriter, r *http.Request, form locationFormData) {
	title := messages.Text("locations.new_title")
	if !form.IsNew {
		title = form.Location.Name
	}
	h.render.InvalidForm(w, r, "admin_location_form", form, func(status int) {
		h.render.ManagementPage(w, r, status, "management_location_edit", title, "locations", locationEditPageData{Form: form})
	})
}

// showNewLocationForm (GET /management/locations/new) shows the empty form.
func (h *Handler) showNewLocationForm(w http.ResponseWriter, r *http.Request) {
	h.render.ManagementPage(w, r, http.StatusOK, "management_location_edit", messages.Text("locations.new_title"), "locations", locationEditPageData{Form: locationFormData{IsNew: true}})
}

// createLocation (POST /management/locations) creates a location and opens its
// page (flash; with HTMX via HX-Redirect). Errors show the form again.
func (h *Handler) createLocation(w http.ResponseWriter, r *http.Request) {
	input := readLocationForm(r)
	location, err := h.service.CreateLocation(r.Context(), input)
	var fieldErrors web.FieldErrors
	if errors.As(err, &fieldErrors) {
		h.renderFormWithErrors(w, r, locationFormData{IsNew: true, Values: input, Errors: fieldErrors})
		return
	}
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.TextWith("locations.created", location.Name))
	web.Redirect(w, r, managementLocationURL(location.ID))
}

// showEditLocationForm (GET /management/locations/{id}/edit) shows the form
// with the saved details.
func (h *Handler) showEditLocationForm(w http.ResponseWriter, r *http.Request) {
	location, found := h.loadLocation(w, r)
	if !found {
		return
	}
	form := locationFormData{Location: location, Values: LocationInput{
		Name: location.Name, Street: location.Street, PostalCode: location.PostalCode, City: location.City,
		WebsiteURL: location.WebsiteURL}, FormVersion: web.FormatFormVersion(location.UpdatedAt)}
	h.render.ManagementPage(w, r, http.StatusOK, "management_location_edit", location.Name, "locations", locationEditPageData{Form: form})
}

// updateLocation (POST /management/locations/{id}) saves name, address and website and
// redirects back to the page of the location (flash; with HTMX via HX-Redirect).
// Errors show the form again. If somebody has saved the location since the form was loaded, nothing is
// saved and 409 asks to reload (with HTMX as a toast, the form stays). After a field error the form keeps
// the submitted state: with the current one the next attempt would overwrite what somebody saved meanwhile.
func (h *Handler) updateLocation(w http.ResponseWriter, r *http.Request) {
	location, found := h.loadLocation(w, r)
	if !found {
		return
	}
	input, loadedUpdatedAt := readLocationForm(r), web.ReadFormVersion(r)
	_, err := h.service.UpdateLocation(r.Context(), location.ID, loadedUpdatedAt, input)
	var fieldErrors web.FieldErrors
	if errors.As(err, &fieldErrors) {
		h.renderFormWithErrors(w, r, locationFormData{Location: location, Values: input, Errors: fieldErrors,
			FormVersion: web.FormatFormVersion(loadedUpdatedAt)})
		return
	}
	if err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errLocationNotFound))
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.Text("common.changes_saved"))
	web.Redirect(w, r, managementLocationURL(location.ID))
}

// ---------- Deletion ----------

// deleteLocation (DELETE /management/locations/{id}) deletes a location including
// its seating plans – not if an event uses it (409). From the page of the
// location (?from=page) it goes back to the list with a flash; in the list
// only the row disappears (empty response, toast).
func (h *Handler) deleteLocation(w http.ResponseWriter, r *http.Request) {
	location, found := h.loadLocation(w, r)
	if !found {
		return
	}
	err := h.service.DeleteLocation(r.Context(), location.ID)
	if errors.Is(err, ErrInUse) {
		err = errLocationInUse
	}
	// Already deleted (e.g. second tab): the goal is reached, so no error
	if err != nil && !errors.Is(err, ErrNotFound) {
		h.render.Fail(w, r, err)
		return
	}
	message := messages.TextWith("locations.deleted", location.Name)
	if r.URL.Query().Get("from") == "page" {
		web.SetFlash(w, web.KindSuccess, message)
		web.Redirect(w, r, "/management/locations")
		return
	}
	web.Toast(w, web.KindSuccess, message)
	w.WriteHeader(http.StatusOK)
}

// ---------- Helper functions ----------

// managementLocationURL is the address of a location in the management.
func managementLocationURL(locationID int64) string {
	return fmt.Sprintf("/management/locations/%d", locationID)
}
