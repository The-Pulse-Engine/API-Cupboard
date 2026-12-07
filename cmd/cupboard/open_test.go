package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestRunOpenNotify(t *testing.T) {
	openErr := errors.New("test startup failure token=private-test-value")
	tests := []struct {
		name   string
		args   []string
		err    error
		status int
		port   int
		notify int
	}{
		{name: "default failure stays terminal only", err: openErr, status: 1, port: 9090},
		{name: "shortcut shows failure", args: []string{"--notify"}, err: openErr, status: 1, port: 9090, notify: 1},
		{name: "opt in preserves custom port", args: []string{"--port", "9000", "--notify"}, err: openErr, status: 1, port: 9000, notify: 1},
		{name: "success stays quiet", args: []string{"--notify"}, port: 9090},
		{name: "invalid usage does not trigger a dialog", args: []string{"--notify", "--port", "0"}, status: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			var port, notifications int
			status := runOpen(tt.args, &stderr, func(p int) error {
				port = p
				return tt.err
			}, func(reason string) {
				notifications++
				if reason != openNotificationBody {
					t.Fatalf("desktop notification used non-curated text: %q", reason)
				}
				if stderr.String() != "cupboard: test startup failure token=private-test-value\n" {
					t.Fatalf("stderr before notification: %q", stderr.String())
				}
			})
			if status != tt.status || port != tt.port || notifications != tt.notify {
				t.Fatalf("got status=%d port=%d notifications=%d; want %d/%d/%d", status, port, notifications, tt.status, tt.port, tt.notify)
			}
			switch {
			case tt.err != nil && stderr.String() != "cupboard: test startup failure token=private-test-value\n":
				t.Fatalf("stderr = %q", stderr.String())
			case status == 0 && stderr.Len() != 0:
				t.Fatalf("unexpected stderr: %q", stderr.String())
			case status == 2 && !strings.Contains(stderr.String(), "usage: cupboard open"):
				t.Fatalf("usage missing from %q", stderr.String())
			}
		})
	}
}

func TestOpenFailureReasonConfiguration(t *testing.T) {
	err := &openLinkPathError{err: errors.New("private config directory")}
	want := "Could not locate the API Cupboard configuration. Run cupboard open in a terminal for details."
	if got := openFailureReason(err); got != want {
		t.Fatalf("desktop diagnostic = %q, want %q", got, want)
	}
}
