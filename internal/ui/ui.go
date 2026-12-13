// Package ui serves the web page and its JSON API on the proxy port.
package ui

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/The-Pulse-Engine/API-Cupboard/internal/reqlog"
	"github.com/The-Pulse-Engine/API-Cupboard/internal/store"
	"github.com/The-Pulse-Engine/API-Cupboard/web"
)

// Handler serves the page at / and the UI under /_ui/. The _ is not valid in a shelf
// name, so the UI can never hide a shelf. Every other request goes to next, the proxy.
// path is shelves.json, token is the session token that every API request must send
// in the X-Cupboard-Token header, and quit stops cupboard serve. Requests to next go into log.
func Handler(path, token string, quit func(), log *reqlog.Log, next http.Handler) http.Handler {
	next = log.Wrap(next)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, web.Files, "index.html")
	})
	mux.Handle("GET /_ui/", http.StripPrefix("/_ui/", http.FileServerFS(web.Files)))

	// The page and its files hold no secret; every API route needs the token (security requirement 5).
	// The check sits on the routes, so it covers every path that the mux sends to one.
	// A header, not a cookie: cookies ignore the port, so the browser would also
	// send a cookie for 127.0.0.1:9090 to every other server on 127.0.0.1.
	api := func(pattern string, h http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Cupboard-Token")), []byte(token)) != 1 {
				http.Error(w, "cupboard: no or wrong session token, run cupboard open (or use the desktop shortcut) to open the UI again", http.StatusUnauthorized)
				return
			}
			h(w, r)
		})
	}
	api("GET /_ui/api/", http.NotFound) // the file server never answers under api/
	api("GET /_ui/api/shelves", func(w http.ResponseWriter, r *http.Request) {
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
	api("GET /_ui/api/log", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(log.Entries())
	})
	clearLog := func(w http.ResponseWriter, r *http.Request) {
		log.Clear()
		w.WriteHeader(http.StatusNoContent)
	}
	api("POST /_ui/api/log", clearLog)
	api("POST /_ui/api/log/clear", clearLog)
	// Without these, the GET /_ui/ file server would answer other methods on
	// this path with 404 instead of 405: clearing is POST only. GET covers HEAD.
	methodNotAllowed := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "cupboard: method not allowed", http.StatusMethodNotAllowed)
	}
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete, http.MethodPatch, http.MethodOptions} {
		mux.HandleFunc(method+" /_ui/api/log/clear", methodNotAllowed)
	}
	api("POST /_ui/api/shelves", put(path, false))
	api("PUT /_ui/api/shelves/{name}", put(path, true))
	api("DELETE /_ui/api/shelves/{name}", func(w http.ResponseWriter, r *http.Request) {
		if err := store.RemoveShelf(path, r.PathValue("name")); err != nil {
			fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	api("POST /_ui/api/quit", func(w http.ResponseWriter, r *http.Request) {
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
// A new upstream URL needs confirm_upstream, so that only the page's confirm dialog can
// send an existing key to another server (security requirement 6).
func put(path string, replace bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			store.Shelf
			Key             string `json:"key"`
			ConfirmUpstream bool   `json:"confirm_upstream"`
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
			shelves, err := store.LoadShelves(path)
			if err != nil {
				fail(w, err)
				return
			}
			i := slices.IndexFunc(shelves, func(s store.Shelf) bool { return s.Name == req.Name })
			if i >= 0 && shelves[i].Upstream != req.Upstream && !req.ConfirmUpstream {
				http.Error(w, "cupboard: the upstream URL changed since the page loaded, or the change needs a confirm; reload the page and try again", http.StatusConflict)
				return
			}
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
