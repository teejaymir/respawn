// Package database encapsulates connection setup and migrations for PostgreSQL
// as well as small helpers for queries that span several areas.
package database

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/textcheck"
)

// Connect builds a connection pool and waits until the database is
// reachable (up to 30 seconds – when started together in the container,
// PostgreSQL is often not ready yet).
func Connect(ctx context.Context, url string) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("creating pool: %w", err)
	}

	var pingError error
	for range 15 {
		if pingError = pool.Ping(ctx); pingError == nil {
			return pool, nil
		}
		select {
		case <-ctx.Done():
			pool.Close()
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}

	pool.Close()
	return nil, fmt.Errorf("database not reachable: %w", pingError)
}

// likeSpecialCharacters escapes %, _ and \, so that search terms do not act as
// LIKE patterns (otherwise a search for "_" would match every entry).
var likeSpecialCharacters = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// SearchPattern turns a search input into a pattern for ILIKE ("contains …").
// An empty input yields an empty text; queries then omit the filter
// (condition: pattern empty OR column ILIKE pattern). Characters PostgreSQL refuses do not count, so
// a search for nothing else is an empty one.
func SearchPattern(query string) string {
	query = strings.TrimSpace(textcheck.MakeStorable(query))
	if query == "" {
		return ""
	}
	return "%" + likeSpecialCharacters.Replace(query) + "%"
}
