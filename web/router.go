// The router as the feature packages see it.

package web

import "net/http"

// Router is the part of http.ServeMux a feature package needs to register its routes. The packages
// take this interface instead of the mux itself, so that internal/server can note every pattern on
// the way: http.ServeMux cannot list its patterns, and the route matrix in test/e2e checks each one.
type Router interface {
	Handle(pattern string, handler http.Handler)
	HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request))
}
