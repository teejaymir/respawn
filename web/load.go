// Loading the record a route is about and turning the shared errors of the stores into answers.

package web

import (
	"context"
	"errors"
	"net/http"

	"respawn/internal/database"
)

// LoadByPathID loads the record whose ID stands in the path under name (e.g. "id"). An invalid ID and
// a record the store does not find answer with notFound, every other error with Fail; found is then
// false and the response already written.
func LoadByPathID[T any](renderer *Renderer, w http.ResponseWriter, r *http.Request, name string, notFound *UserError,
	load func(ctx context.Context, id int64) (T, error)) (record T, found bool) {
	var none T
	id, isValid := PathID(r, name)
	if !isValid {
		renderer.Fail(w, r, notFound)
		return none, false
	}
	record, err := load(r.Context(), id)
	if err != nil {
		renderer.Fail(w, r, TranslateStoreError(err, notFound))
		return none, false
	}
	return record, true
}

// TranslateStoreError turns the shared errors of the stores into messages for the user:
// database.ErrNotFound into notFound (404 with the message of the area), database.ErrChanged into
// ErrFormOutdated (409). Every other error, also nil, stays as it is.
func TranslateStoreError(err error, notFound *UserError) error {
	switch {
	case errors.Is(err, database.ErrNotFound):
		return notFound
	case errors.Is(err, database.ErrChanged):
		return ErrFormOutdated
	}
	return err
}
