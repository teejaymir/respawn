// The gate of the restricted events (internal/eventaccess): every address below /events/{id}
// answers 404 to a viewer who must not know of the event, whatever package serves it. It sits in
// front of the routes, so a new route below that address cannot be forgotten.

package server

import (
	"context"
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/eventaccess"
	"respawn/web"
)

// eventVisibility answers whether an event exists and the viewer may see it (eventaccess.IsVisible).
type eventVisibility func(ctx context.Context, eventID int64, viewer eventaccess.Viewer) (bool, error)

// orderPayerVisibility answers whether the payer of a PayPal order of the event may see the event
// (payments.Service.CanOrderPayerSeeEvent).
type orderPayerVisibility func(ctx context.Context, eventID int64, orderID string) (bool, error)

// gateEventRoutes puts the check in front of next. It runs inside the sessions, so the viewer is
// the user of the request.
//
// A missing event and a hidden one get the same answer, web.ErrEventNotFound, before anything
// else looks at the request – even before the login check of a route: a POST without login would
// otherwise be sent to the login for the one and get 404 for the other, which names the event.
//
// The gate is a router of its own so that it reads the address exactly like the router behind it
// does (escaped characters, "+5" as an ID, …). An ID that is no number goes through: the route
// answers it with its own 404.
func gateEventRoutes(isVisible eventVisibility, canOrderPayerSeeEvent orderPayerVisibility, fail func(http.ResponseWriter, *http.Request, error),
	next http.Handler) http.Handler {
	// check lets the request through if mayPass says so for the event in the address
	check := func(mayPass func(r *http.Request, eventID int64) (bool, error)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			eventID, found := web.PathID(r, "id")
			if !found {
				next.ServeHTTP(w, r)
				return
			}
			isAllowed, err := mayPass(r, eventID)
			switch {
			case err != nil:
				fail(w, r, err)
			case !isAllowed:
				fail(w, r, web.ErrEventNotFound)
			default:
				next.ServeHTTP(w, r)
			}
		}
	}

	// mayViewerPass: the user of the request sees the event
	mayViewerPass := func(r *http.Request, eventID int64) (bool, error) {
		return isVisible(r.Context(), eventID, eventaccess.ViewerOf(auth.CurrentUserFrom(r.Context())))
	}

	// mayViewerOrPayerPass: the way back from PayPal. PayPal on a phone often returns in another
	// browser, where nobody is logged in; then what counts is whether the payer of the order in the
	// address may see the event. Only the payer (and PayPal) knows the order ID.
	mayViewerOrPayerPass := func(r *http.Request, eventID int64) (bool, error) {
		if isAllowed, err := mayViewerPass(r, eventID); err != nil || isAllowed {
			return isAllowed, err
		}
		return canOrderPayerSeeEvent(r.Context(), eventID, r.URL.Query().Get("token"))
	}

	gate := http.NewServeMux()
	gate.HandleFunc("/events/{id}", check(mayViewerPass))
	gate.HandleFunc("/events/{id}/{rest...}", check(mayViewerPass))
	gate.HandleFunc("GET /events/{id}/payment/return", check(mayViewerOrPayerPass))
	gate.HandleFunc("GET /events/{id}/payment/cancel", check(mayViewerOrPayerPass))
	gate.Handle("/", next)
	return gate
}
