package proxy

import (
	"bufio"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// sseUpstream sends three events. Before each next event it waits until the test
// sends on next. If the request is canceled first, it closes canceled.
func sseUpstream(t *testing.T) (ts *httptest.Server, next chan struct{}, canceled chan struct{}) {
	next, canceled = make(chan struct{}), make(chan struct{})
	testDone := make(chan struct{})
	ts = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for i := 1; i <= 3; i++ {
			fmt.Fprintf(w, "data: event %d\n\n", i)
			w.(http.Flusher).Flush()
			select {
			case <-next:
			case <-r.Context().Done():
				close(canceled)
				return
			case <-testDone: // a failed test must not hang in ts.Close
				return
			}
		}
	}))
	t.Cleanup(ts.Close)
	t.Cleanup(func() { close(testDone) }) // runs before ts.Close
	return ts, next, canceled
}

// openStream starts the proxy on a real port and opens the event stream through it.
func openStream(t *testing.T, ts *httptest.Server) (*http.Response, *bufio.Reader) {
	t.Helper()
	port := start(t, Handler(shelvesFor(ts), readTestKey, ts.Client().Transport))
	// If the proxy holds events back, the read blocks; the timeout turns that into a failure.
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/root/stream", port))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp, bufio.NewReader(resp.Body)
}

func TestStreamsEventsOneByOne(t *testing.T) {
	ts, next, _ := sseUpstream(t)
	resp, events := openStream(t, ts)
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("Content-Type %q", ct)
	}
	for i := 1; i <= 3; i++ {
		// The upstream sends event i+1 only after this read, so a buffering proxy fails here.
		line, err := events.ReadString('\n')
		if err != nil || line != fmt.Sprintf("data: event %d\n", i) {
			t.Fatalf("event %d: %q, %v", i, line, err)
		}
		if blank, _ := events.ReadString('\n'); blank != "\n" {
			t.Fatalf("event %d: no blank line after it", i)
		}
		next <- struct{}{}
	}
}

func TestClientCloseCancelsUpstream(t *testing.T) {
	ts, _, canceled := sseUpstream(t)
	resp, events := openStream(t, ts)
	if line, err := events.ReadString('\n'); err != nil || !strings.HasPrefix(line, "data: event 1") {
		t.Fatalf("first event: %q, %v", line, err)
	}
	resp.Body.Close() // the client goes away in the middle of the stream
	select {
	case <-canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("the upstream request was not canceled")
	}
}
