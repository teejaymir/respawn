// The event service: what it is built from, and reading events for the pages. Registering and withdrawing is in
// service_registration.go, the participant list and the changes of the orga in service_attendees.go, the form in
// service_form.go, the check-in desk in service_check_in.go and service_check_in_person.go.

package events

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/auth"
	"respawn/internal/credentials"
	"respawn/internal/eventaccess"
	"respawn/internal/hooks"
	"respawn/internal/locations"
	"respawn/internal/payments"
	"respawn/internal/seats"
	"respawn/internal/teamplan"
	"respawn/internal/tournaments"
)

// Service carries out everything that can be done with an event and its registrations. The acting account comes
// as a parameter; whether it has the permission of the page is checked by the guard of the route.
type Service struct {
	store       *Store
	accounts    *auth.Store          // accounts the orga registers and the desk shows, and the roles that see a restricted event
	credentials *credentials.Service // names, birth date and LAN card the desk corrects (also in Keycloak)
	locations   *locations.Service   // choice and check of location and seating plan in the form
	seats       *seats.Service       // telling people whose seat went because the event costs an entry fee now
	teamplan    *teamplan.Service    // whether the event has a team planning
	payments    *payments.Service    // money PayPal holds for a registration, refunds, whether paying online works
	tournaments *tournaments.Service // tournaments of an event, removing entries when someone may no longer take part
	timeZone    *time.Location       // the start of an event counts in it for the minimum age
	log         *slog.Logger
	// Registered fires after a new registration is saved – the member's own and the orga's, only when the
	// registration did not exist yet; status changes are not reported. internal/app adds the notification core
	// (confirmation mail), so events does not import it. The receivers run in the request, so they should be quick.
	Registered *hooks.Hook[Registration]
}

// Dependencies is everything the service needs.
type Dependencies struct {
	DB          *pgxpool.Pool
	Accounts    *auth.Store
	Credentials *credentials.Service
	Locations   *locations.Service
	Seats       *seats.Service
	Teamplan    *teamplan.Service
	Payments    *payments.Service
	Tournaments *tournaments.Service
	TimeZone    *time.Location
	Log         *slog.Logger
}

// NewService creates the service.
func NewService(dependencies Dependencies) *Service {
	return &Service{store: NewStore(dependencies.DB), accounts: dependencies.Accounts,
		credentials: dependencies.Credentials, locations: dependencies.Locations, seats: dependencies.Seats, teamplan: dependencies.Teamplan,
		payments: dependencies.Payments, tournaments: dependencies.Tournaments, timeZone: dependencies.TimeZone,
		log:        dependencies.Log,
		Registered: hooks.New[Registration]("registered for event", dependencies.Log)}
}

// ---------- Events ----------

// Get returns an event with the registration, seat and payment state of viewerID (0 = nobody); ErrNotFound if
// there is none. It does not ask whether the viewer may see a restricted event: the gate in internal/server has
// done that for every address below /events/{id}, and the management sees all.
func (s *Service) Get(ctx context.Context, eventID, viewerID int64) (Event, error) {
	return s.store.Get(ctx, eventID, viewerID)
}

// List returns one page of all events for the management (latest start first) and the total count.
func (s *Service) List(ctx context.Context, limit, offset int) ([]Event, int, error) {
	return s.store.List(ctx, limit, offset)
}

// ListUpcoming returns the running and upcoming events the viewer may see, the next one first.
func (s *Service) ListUpcoming(ctx context.Context, viewer eventaccess.Viewer) ([]Event, error) {
	return s.store.ListUpcoming(ctx, viewer)
}

// ListPast returns the last past events the viewer may see, the most recent first.
func (s *Service) ListPast(ctx context.Context, viewer eventaccess.Viewer, limit int) ([]Event, error) {
	return s.store.ListPast(ctx, viewer, limit)
}

// ListVisibleRoles returns the roles that see a restricted event; empty for an unrestricted one.
func (s *Service) ListVisibleRoles(ctx context.Context, eventID int64) ([]VisibleRole, error) {
	return s.store.ListVisibleRoles(ctx, eventID)
}

// Delete deletes an event with everything that belongs to it: ErrHasPaidAttendees with paid participants,
// ErrHasPayments while PayPal holds money of it, ErrNotFound if it does not exist (anymore).
func (s *Service) Delete(ctx context.Context, eventID int64) error {
	return s.store.Delete(ctx, eventID)
}

// ---------- Cards ----------

// LoadUpcomingCards returns the running and upcoming events the viewer (nil = not logged in: unrestricted events
// only) may see as cards – for the home page and /events.
func (s *Service) LoadUpcomingCards(ctx context.Context, viewer *auth.CurrentUser) ([]Card, error) {
	upcomingEvents, err := s.ListUpcoming(ctx, eventaccess.ViewerOf(viewer))
	if err != nil {
		return nil, err
	}
	return s.NewCards(upcomingEvents, viewer), nil
}

// NewCards wraps events loaded for the viewer (nil = not logged in) as cards.
func (s *Service) NewCards(events []Event, viewer *auth.CurrentUser) []Card {
	return newCards(events, viewer, s.timeZone, s.payments.IsAvailable())
}

// ---------- Tournaments of an event ----------

// EventTournaments are the tournaments of an event and what the viewer has left for them. The free tokens
// (budget − spent, can be negative after a budget reduction) are only filled for those who may take part.
type EventTournaments struct {
	Tournaments     []tournaments.Tournament
	HasTokenBalance bool
	FreeTokens      int
	MaxTokens       int
}

// ListTournaments returns the tournaments of an event for the management.
func (s *Service) ListTournaments(ctx context.Context, eventID int64) ([]tournaments.Tournament, error) {
	return s.tournaments.ListTournaments(ctx, eventID)
}

// LoadTournaments returns the tournaments of an event for its page. Whether the viewer (nil = not logged in) may
// take part is decided by their status in the event, which must have been loaded for them, with the same rule as
// entering a tournament (attendance.Rules).
func (s *Service) LoadTournaments(ctx context.Context, event Event, viewer *auth.CurrentUser) (EventTournaments, error) {
	eventTournaments, err := s.tournaments.ListTournaments(ctx, event.ID)
	if err != nil || len(eventTournaments) == 0 {
		return EventTournaments{}, err
	}
	loaded := EventTournaments{Tournaments: eventTournaments}
	if viewer != nil && event.Rules().CanPlay(event.ViewerStatus) {
		spentTokens, maxTokens, err := s.tournaments.TokenBalance(ctx, event.ID, viewer.ID)
		if err != nil {
			return EventTournaments{}, err
		}
		loaded.HasTokenBalance, loaded.FreeTokens, loaded.MaxTokens = true, maxTokens-spentTokens, maxTokens
	}
	return loaded, nil
}
