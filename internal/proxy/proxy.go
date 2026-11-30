package proxy

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strings"

	"github.com/The-Pulse-Engine/API-Cupboard/internal/store"
	"github.com/zalando/go-keyring"
)

// Handler routes /<shelf>/<path> to the shelf's upstream URL and adds the shelf's key.
// load and readKey are called for each request, so a change from cupboard add
// applies without a restart. transport is nil except in tests.
func Handler(load func() ([]store.Shelf, error), readKey func(shelf string) (string, error), transport http.RoundTripper) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Split the escaped path, so /open%2fai/x is the shelf "open%2fai", not "open".
		name, rest, slash := strings.Cut(strings.TrimPrefix(r.URL.EscapedPath(), "/"), "/")
		if !store.ValidName(name) {
			http.Error(w, "cupboard: no such shelf", http.StatusNotFound)
			return
		}
		if slash {
			rest = "/" + rest
		}
		restPath, err := url.PathUnescape(rest)
		if err != nil || hasDotSegment(restPath) {
			http.Error(w, "cupboard: the path has . or .. segments", http.StatusBadRequest)
			return
		}

		shelves, err := load()
		if err != nil {
			http.Error(w, "cupboard: "+err.Error(), http.StatusInternalServerError)
			return
		}
		i := slices.IndexFunc(shelves, func(s store.Shelf) bool { return s.Name == name })
		if i < 0 {
			http.Error(w, fmt.Sprintf("cupboard: no shelf %q, run cupboard add %s", name, name), http.StatusNotFound)
			return
		}
		shelf := shelves[i]
		// Browsers send Origin on cross-origin calls; some (image loads, links) send only
		// Sec-Fetch-Site. Websites must not spend your keys (security requirement 4).
		origin := r.Header.Get("Origin")
		if origin == "" && r.Header.Get("Sec-Fetch-Site") == "cross-site" ||
			origin != "" && !slices.Contains(shelf.AllowOrigins, origin) {
			http.Error(w, fmt.Sprintf("cupboard: shelf %q does not allow requests from web pages at this origin", name), http.StatusForbidden)
			return
		}
		if origin != "" && r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
			// Answer the preflight here; the upstream never sees it.
			allowCORS(w.Header(), origin)
			w.Header().Set("Access-Control-Allow-Methods", r.Header.Get("Access-Control-Request-Method"))
			if h := r.Header.Get("Access-Control-Request-Headers"); h != "" {
				w.Header().Set("Access-Control-Allow-Headers", h)
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}

		target, err := url.Parse(shelf.Upstream)
		// LoadShelves checks this too, but never send a request in clear text (security requirement 7).
		if err != nil || target.Scheme != "https" || target.Hostname() == "" {
			http.Error(w, fmt.Sprintf("cupboard: shelf %q has no https upstream", name), http.StatusBadGateway)
			return
		}

		key, err := readKey(name)
		if errors.Is(err, keyring.ErrNotFound) {
			http.Error(w, fmt.Sprintf("cupboard: shelf %q has no key in the keychain, run: %s", name, addCommand(shelf)), http.StatusBadGateway)
			return
		}
		if err != nil {
			http.Error(w, fmt.Sprintf("cupboard: shelf %q: cannot read the key: %v", name, err), http.StatusBadGateway)
			return
		}

		rp := &httputil.ReverseProxy{
			// Rewrite, not Director: after Director, Go deletes headers that the client
			// names in Connection, and that would include an injected key header.
			Rewrite: func(pr *httputil.ProxyRequest) {
				pr.SetURL(target) // scheme, host, query, and the upstream Host header
				// SetURL would add a / to "/openai", so join the base path and the rest here.
				// Path and RawPath must match, or Go drops RawPath and %2F becomes /.
				pr.Out.URL.Path = strings.TrimSuffix(target.Path, "/") + restPath
				pr.Out.URL.RawPath = strings.TrimSuffix(target.EscapedPath(), "/") + rest

				// The client's own credentials (an SDK's dummy key, cookies) never reach
				// the upstream (security requirement 9).
				for _, h := range []string{"Authorization", "Proxy-Authorization", "Cookie"} {
					pr.Out.Header.Del(h)
				}
				switch shelf.Inject {
				case "bearer":
					pr.Out.Header.Set("Authorization", "Bearer "+key)
				case "basic": // the key is stored as user:password
					pr.Out.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(key)))
				case "header": // Set replaces any value that the client sent
					pr.Out.Header.Set(shelf.Header, key)
				case "query":
					pr.Out.URL.RawQuery = setQuery(pr.Out.URL.RawQuery, shelf.Query, key)
				}
			},
			// Replace the upstream's CORS headers: some APIs send *, and only the
			// shelf's allow_origins decides which web pages may read the answer.
			ModifyResponse: func(resp *http.Response) error {
				for k := range resp.Header {
					if strings.HasPrefix(k, "Access-Control-") {
						resp.Header.Del(k)
					}
				}
				if origin != "" {
					allowCORS(resp.Header, origin)
				}
				return nil
			},
			// Send each chunk at once, so server-sent events (LLM token streams) are not held back.
			// Go already does this for text/event-stream; -1 makes it true for every response.
			FlushInterval: -1,
			Transport:     transport,
			// The default handler logs the full upstream URL, which holds the key with query
			// injection (security requirement 8). Transport errors name the cause but never
			// the URL; TestUpstreamDownHidesTheURL and TestUpstreamDownHidesTheQueryKey guard that.
			ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
				http.Error(w, fmt.Sprintf("cupboard: shelf %q: the upstream request failed: %v", name, err), http.StatusBadGateway)
			},
		}
		rp.ServeHTTP(w, r)
	})
}

// setQuery removes every name parameter from the raw query and adds name=value at the end.
// The other parameters keep their order and encoding.
func setQuery(raw, name, value string) string {
	var kept []string
	for _, part := range strings.Split(raw, "&") {
		k, _, _ := strings.Cut(part, "=")
		if k, err := url.QueryUnescape(k); part == "" || err == nil && k == name {
			continue
		}
		kept = append(kept, part)
	}
	return strings.Join(append(kept, url.QueryEscape(name)+"="+url.QueryEscape(value)), "&")
}

// addCommand is the cupboard add command that stores a new key and keeps the shelf as it is.
// Without the flags, add --force would reset the inject mode to bearer.
// It leaves out the upstream URL: proxy errors never show it, because a hand-edited
// shelves.json can hold a secret there (security requirement 8).
func addCommand(s store.Shelf) string {
	cmd := fmt.Sprintf("cupboard add %s --force --upstream URL --inject %s", s.Name, s.Inject)
	switch s.Inject {
	case "header":
		cmd += " --header " + s.Header
	case "query":
		cmd += " --query " + s.Query
	}
	return cmd + ", with the URL that cupboard list shows"
}

func hasDotSegment(path string) bool {
	return slices.ContainsFunc(strings.Split(path, "/"), func(s string) bool { return s == "." || s == ".." })
}

func allowCORS(h http.Header, origin string) {
	h.Set("Access-Control-Allow-Origin", origin) // one origin, never *
	h.Add("Vary", "Origin")
}
