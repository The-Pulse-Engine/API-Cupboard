// Package reqlog keeps the last proxy requests in memory for the UI.
package reqlog

import (
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/The-Pulse-Engine/API-Cupboard/internal/store"
)

// Size is how many requests the log keeps.
const Size = 200

// Entry is one request. It has no headers, query or body, so it never holds a key
// (security requirement 8): the proxy adds keys only to the upstream request.
type Entry struct {
	Time      time.Time `json:"time"`
	Shelf     string    `json:"shelf"`
	Method    string    `json:"method"`
	Path      string    `json:"path"`
	Status    int       `json:"status"`
	LatencyMS int64     `json:"latency_ms"`
}

// Log is a ring buffer of the last Size entries. It is safe for many goroutines.
type Log struct {
	mu      sync.Mutex
	entries [Size]Entry
	n       int // entries added so far
}

func (l *Log) add(e Entry) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries[l.n%Size] = e
	l.n++
}

// Clear empties the log.
func (l *Log) Clear() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = [Size]Entry{}
	l.n = 0
}

// Entries returns the entries, newest first.
func (l *Log) Entries() []Entry {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]Entry, 0, min(l.n, Size))
	for i := l.n - 1; i >= 0 && i >= l.n-Size; i-- {
		out = append(out, l.entries[i%Size])
	}
	return out
}

// Wrap logs every request that next serves, also one that ends in a panic (a client that left mid-stream).
func (l *Log) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		defer func() {
			// The path only, never the query: a client can send its own key there.
			path := r.URL.EscapedPath()
			if len(path) > 300 {
				path = path[:300] + "..." // the log is in memory, and a path can be up to 1 MB
			}
			shelf, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
			if !store.ValidName(shelf) {
				shelf = ""
			}
			method := r.Method
			if len(method) > 16 { // Go accepts any token as a method, up to 1 MB
				method = "OTHER"
			}
			status := sw.status()
			if sw.code == 0 && r.Header.Get("Upgrade") != "" {
				status = http.StatusSwitchingProtocols // the proxy took over the connection and wrote 101 itself
			}
			l.add(Entry{Time: start, Shelf: shelf, Method: method, Path: path, Status: status, LatencyMS: time.Since(start).Milliseconds()})
		}()
		next.ServeHTTP(sw, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	code int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.code == 0 && code >= 200 { // 1xx answers come before the real one
		w.code = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.code == 0 {
		w.code = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach Flush, which the proxy needs for streams.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *statusWriter) status() int {
	if w.code == 0 {
		return http.StatusOK // the handler wrote nothing, so the server sends 200
	}
	return w.code
}
