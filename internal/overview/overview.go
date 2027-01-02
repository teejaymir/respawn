// Package overview puts together the cards of Admin → Übersicht: how the instance is doing at a
// glance – security, who is on the site right now, the state of the connections (Discord, Web-Push,
// e-mail, PayPal, Keycloak), the accounts and the running version.
//
// Every card is built from numbers and states, never from settings, secrets or event data: the
// cards of a connection show whether it is on, whether it works and how full its queue is, and
// they lead to the page where the connection is set up. A card is only shown to somebody who may open
// that page – each source names the permissions of it – so the overview shows nobody more than the
// pages behind it. A card that cannot be loaded shows that it could not, the rest of the page is
// unaffected.
//
// Files: overview.go holds the types and the loop over the sources, cards.go one function per
// card that turns plain numbers into a card (and is tested without a database), sources.go reads
// the numbers from the services. The texts are in web/templates/messages/overview.tmpl.
// internal/admin renders the cards; this package imports the services, none of them imports it.
package overview

import (
	"context"
	"log/slog"
	"time"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// State is the traffic light of a card.
type State string

// The states of a card. StateOff is a connection that is switched off (not a fault).
const (
	StateOK      State = "ok"
	StateWarning State = "warning"
	StateError   State = "error"
	StateOff     State = "off"
)

// Row is one line of a card: what is counted and the number or word.
type Row struct {
	Label string
	Value string
}

// Card is one tile of the overview.
type Card struct {
	Title string
	// State and StateLabel say how it is going; a card without StateLabel shows no state (the counters of the
	// accounts and of the visitors are not good or bad).
	State      State
	StateLabel string
	Rows       []Row
	// Hint is a short note below the rows ("the number is an approximation").
	Hint string
	// LinkURL is the page behind the card; empty = the card has no page.
	LinkURL string
	// HasUnreadableSecret: a stored password or token could not be decrypted (APP_SECRET_KEY changed);
	// the card "System" lists such connections.
	HasUnreadableSecret bool
}

// source is a card with the permissions needed to see it. permissions is empty for the cards every
// administrator may see (the route Admin → Übersicht needs admin.access anyway).
type source struct {
	permissions []auth.Permission
	title       string // title of the card, shown when loading fails
	// load reads the numbers. Almost every card is the same for everybody who may see it; what only administrators may see on it
	// depends on the viewer.
	load func(ctx context.Context, viewer *auth.CurrentUser, now time.Time) (Card, error)
}

// Service builds the cards for a viewer.
type Service struct {
	sources  []source
	location *time.Location
	log      *slog.Logger
	now      func() time.Time
	// readSystem returns what the card "System" shows of the running program (version, start, theme)
	readSystem func() systemFigures
}

// Snapshot is what the page shows: the cards and when they were put together.
type Snapshot struct {
	Cards          []Card
	UpdatedAtLabel string // "18:04"
}

// Snapshot loads the cards of the viewer and notes the time.
func (s *Service) Snapshot(ctx context.Context, viewer *auth.CurrentUser) Snapshot {
	return Snapshot{Cards: s.Cards(ctx, viewer), UpdatedAtLabel: web.FormatTime(s.now(), s.location)}
}

// Cards returns the cards the viewer may see, in the order of the page: the sources one after the
// other, at the end the card "System", which names the connections of the visible cards whose
// secret is unreadable. A source that fails becomes a card that says so; the error is logged.
func (s *Service) Cards(ctx context.Context, viewer *auth.CurrentUser) []Card {
	now := s.now()
	var cards []Card
	for _, source := range s.sources {
		if !canSee(viewer, source.permissions) {
			continue
		}
		card, err := source.load(ctx, viewer, now)
		if err != nil {
			s.log.Warn("overview card could not be loaded", "card", source.title, "error", err)
			card = Card{Title: source.title, State: StateError, StateLabel: messages.Text("overview.state_unavailable")}
		}
		cards = append(cards, card)
	}
	return append(cards, s.systemCard(cards))
}

// canSee reports whether the viewer has every permission.
func canSee(viewer *auth.CurrentUser, permissions []auth.Permission) bool {
	for _, permission := range permissions {
		if !viewer.Can(permission) {
			return false
		}
	}
	return true
}

// systemCard builds the card "System" from the version, the start time, the theme and the visible
// cards (their unreadable secrets).
func (s *Service) systemCard(visibleCards []Card) Card {
	var unreadableTitles []string
	for _, card := range visibleCards {
		if card.HasUnreadableSecret {
			unreadableTitles = append(unreadableTitles, card.Title)
		}
	}
	figures := s.readSystem()
	figures.UnreadableSecretTitles = unreadableTitles
	return buildSystemCard(figures, s.location)
}
