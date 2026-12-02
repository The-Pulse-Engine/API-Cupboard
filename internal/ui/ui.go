// Package ui serves the web page and its JSON API on the proxy port.
package ui

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/The-Pulse-Engine/API-Cupboard/internal/store"
	"github.com/The-Pulse-Engine/API-Cupboard/web"
)

// Handler serves the page at / and the UI under /_ui/. The _ is not valid in a shelf
// name, so the UI can never hide a shelf. Every other request goes to next, the proxy.
// path is shelves.json, and quit stops cupboard serve.
func Handler(path string, quit func(), next http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, web.Files, "index.html")
	})
	mux.Handle("GET /_ui/", http.StripPrefix("/_ui/", http.FileServerFS(web.Files)))
	mux.HandleFunc("GET /_ui/api/shelves", func(w http.ResponseWriter, r *http.Request) {
		shelves, err := store.LoadShelves(path)
		if err != nil {
			fail(w, err)
			return
		}
		if shelves == nil {
			shelves = []store.Shelf{} // [] for the page, not null
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(shelves) // Shelf has no key field, so no key is ever sent
	})
	mux.HandleFunc("POST /_ui/api/shelves", put(path, false))
	mux.HandleFunc("PUT /_ui/api/shelves/{name}", put(path, true))
	mux.HandleFunc("DELETE /_ui/api/shelves/{name}", func(w http.ResponseWriter, r *http.Request) {
		if err := store.RemoveShelf(path, r.PathValue("name")); err != nil {
			fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /_ui/api/quit", func(w http.ResponseWriter, r *http.Request) {
		// Answer first: cupboard serve waits for open requests when it stops, this one too.
		w.WriteHeader(http.StatusNoContent)
		quit()
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Route by hand, not with a mux in front of the proxy: a mux cleans paths and
		// redirects, and the proxy must see /shelf/../x to refuse it. Use the escaped
		// path, as the proxy does, so /%5Fui/ is a (bad) shelf name and not the UI.
		if p := r.URL.EscapedPath(); p != "/" && !strings.HasPrefix(p, "/_ui/") {
			next.ServeHTTP(w, r)
			return
		}
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-store")
		// Browsers send Origin with every POST, PUT and DELETE. Only the page itself may
		// change shelves, so a website cannot point a shelf's upstream at its own server.
		// The Host check already ran, so r.Host is this server.
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("Origin") != "http://"+strings.ToLower(r.Host) {
			http.Error(w, "cupboard: UI changes must come from the cupboard page itself", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// put adds a shelf (POST) or replaces the named one (PUT). An empty key keeps the current key.
func put(path string, replace bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			store.Shelf
			Key string `json:"key"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		dec.DisallowUnknownFields()
		// Decode errors can quote the body, and the body holds the key, so the message is fixed.
		if err := dec.Decode(&req); err != nil {
			http.Error(w, "cupboard: the request is not valid shelf JSON", http.StatusBadRequest)
			return
		}
		if replace {
			req.Name = r.PathValue("name")
		}
		if err := store.PutShelf(path, req.Shelf, req.Key, replace); err != nil {
			fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func fail(w http.ResponseWriter, err error) {
	code := http.StatusInternalServerError
	switch {
	case errors.Is(err, store.ErrExists):
		code = http.StatusConflict
	case errors.Is(err, store.ErrNoShelf):
		code = http.StatusNotFound
	case errors.Is(err, store.ErrBadName), errors.Is(err, store.ErrBadUpstream), errors.Is(err, store.ErrBadInject),
		errors.Is(err, store.ErrBadOrigin), errors.Is(err, store.ErrBadKey):
		code = http.StatusBadRequest
	}
	http.Error(w, "cupboard: "+err.Error(), code)
}
