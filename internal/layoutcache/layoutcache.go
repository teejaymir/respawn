// Package layoutcache keeps in memory what the layout shows on nearly every page: the linked articles
// (menu "Infos", footer) and the sponsors of the sidebar. A database query per page view would be
// unnecessary, because these lists only change when somebody edits them. The service of the area reloads
// its cache after every such change.
package layoutcache

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"respawn/internal/detach"
)

// reloadTimeout ends a reload that hangs, so that it does not keep the following ones waiting.
const reloadTimeout = 10 * time.Second

// Cache holds one value and the function that loads it anew.
type Cache[T any] struct {
	name string // for the log
	load func(ctx context.Context) (T, error)

	// reloadMutex covers loading and storing together, valueMutex only the value: pages read on while
	// a reload is waiting for the database
	reloadMutex sync.Mutex
	valueMutex  sync.RWMutex
	value       T
}

// New creates an empty cache, name is for the log; call Reload before the first Get. load has to build a new value every time
// and must not modify an old one: readers may still hold it.
func New[T any](name string, load func(ctx context.Context) (T, error)) *Cache[T] {
	return &Cache[T]{name: name, load: load}
}

// Get returns the current value. Callers must not modify it.
func (cache *Cache[T]) Get() T {
	cache.valueMutex.RLock()
	defer cache.valueMutex.RUnlock()
	return cache.value
}

// Reload loads the value anew. On an error the previous value stays.
//
// Reloads run one after another. Otherwise one that read before a change could finish after the one
// that read behind it, and a withdrawn article would stay in the menu until the next change. For the same
// reason the end of ctx does not stop it: the change is saved already, even if the browser is gone.
func (cache *Cache[T]) Reload(ctx context.Context) error {
	cache.reloadMutex.Lock()
	defer cache.reloadMutex.Unlock()

	loadContext, cancel := detach.FromRequest(ctx, reloadTimeout)
	defer cancel()
	value, err := cache.load(loadContext)
	if err != nil {
		return err
	}
	cache.valueMutex.Lock()
	cache.value = value
	cache.valueMutex.Unlock()
	return nil
}

// ReloadAfter loads the value anew after a change and passes the error of the change on. It does so after a
// failed change as well if the request was aborted: PostgreSQL may have saved the change although the
// answer did not arrive. An error of the reload is only logged; the previous value then stays until the next change.
func (cache *Cache[T]) ReloadAfter(ctx context.Context, log *slog.Logger, changeError error) error {
	if changeError != nil && ctx.Err() == nil {
		return changeError
	}
	if err := cache.Reload(ctx); err != nil {
		log.Error("reloading part of the layout", "part", cache.name, "err", err)
	}
	return changeError
}
