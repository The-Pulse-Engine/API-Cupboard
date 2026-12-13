package store

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"
)

// failWith makes the named hook fail for one test.
func failWith[T any](t *testing.T, hook *T, fake T) {
	old := *hook
	*hook = fake
	t.Cleanup(func() { *hook = old })
}

func putTestShelf(t *testing.T) (path string, s Shelf) {
	t.Helper()
	keyring.MockInit()
	path = filepath.Join(t.TempDir(), "shelves.json")
	s = Shelf{Name: "b", Upstream: "https://x.com", Inject: "bearer"}
	if err := PutShelf(path, s, "old", false); err != nil {
		t.Fatal(err)
	}
	return path, s
}

func wantKey(t *testing.T, shelf, want string) {
	t.Helper()
	if got, err := ReadKey(shelf); err != nil || got != want {
		t.Fatalf("ReadKey(%q) = %q, %v, want %q", shelf, got, err, want)
	}
}

func TestPutShelfWriteFailsUndoesKeychain(t *testing.T) {
	path, s := putTestShelf(t)
	failWith(t, &saveShelves, func(string, []Shelf) error { return errors.New("disk full") })

	if err := PutShelf(path, Shelf{Name: "a", Upstream: "https://x.com", Inject: "bearer"}, "k", false); err == nil {
		t.Fatal("new shelf: no error")
	}
	if _, err := ReadKey("a"); !errors.Is(err, keyring.ErrNotFound) {
		t.Fatalf("new shelf: key left in keychain: %v", err)
	}
	s.Upstream = "https://y.com"
	if err := PutShelf(path, s, "new", true); err == nil {
		t.Fatal("replace: no error")
	}
	wantKey(t, "b", "old")
}

func TestPutShelfStopsWhenOldKeyUnreadable(t *testing.T) {
	path, s := putTestShelf(t)
	failWith(t, &readOldKey, func(string) (string, error) { return "", errors.New("keychain locked") })
	s.Upstream = "https://y.com"
	if err := PutShelf(path, s, "new", true); err == nil || !strings.Contains(err.Error(), "keychain locked") {
		t.Fatalf("err = %v", err)
	}
	wantKey(t, "b", "old")
	if got, _ := LoadShelves(path); got[0].Upstream != "https://x.com" {
		t.Fatalf("shelves = %v", got)
	}
}

func TestPutShelfEmptyKeyKeepsKey(t *testing.T) {
	path, s := putTestShelf(t)
	if err := PutShelf(path, s, "", false); !errors.Is(err, ErrExists) {
		t.Fatalf("without replace: err = %v", err)
	}
	s.Upstream = "https://y.com"
	if err := PutShelf(path, s, "", true); err != nil {
		t.Fatal(err)
	}
	wantKey(t, "b", "old")
	if got, _ := LoadShelves(path); got[0].Upstream != "https://y.com" {
		t.Fatalf("shelves = %v", got)
	}
	// The kept key still goes through the key checks.
	s.Inject = "basic"
	if err := PutShelf(path, s, "", true); !errors.Is(err, ErrBadKey) {
		t.Fatalf("basic with a kept key that has no colon: err = %v", err)
	}
	s.Inject, s.Upstream = "bearer", "https://y.com/?key=old"
	if err := PutShelf(path, s, "", true); !errors.Is(err, ErrBadKey) || strings.Contains(err.Error(), "=old") {
		t.Fatalf("kept key in the upstream: err = %v", err)
	}
	// A new shelf has no key to keep, even when the keychain has one left over for its name.
	if err := SaveKey("c", "leftover"); err != nil {
		t.Fatal(err)
	}
	for _, replace := range []bool{false, true} {
		if err := PutShelf(path, Shelf{Name: "c", Upstream: "https://x.com", Inject: "bearer"}, "", replace); !errors.Is(err, ErrBadKey) {
			t.Fatalf("new shelf without a key, replace %v: err = %v", replace, err)
		}
	}
	if got, _ := LoadShelves(path); len(got) != 1 || got[0].Upstream != "https://y.com" || got[0].Inject != "bearer" {
		t.Fatalf("a refused change was saved: %v", got)
	}
}

func TestRenameShelf(t *testing.T) {
	path, _ := putTestShelf(t)
	if err := RenameShelf(path, "b", "c"); err != nil {
		t.Fatal(err)
	}
	wantKey(t, "c", "old")
	if _, err := ReadKey("b"); !errors.Is(err, keyring.ErrNotFound) {
		t.Fatalf("old key left in keychain: %v", err)
	}
	if got, _ := LoadShelves(path); len(got) != 1 || got[0].Name != "c" || got[0].Upstream != "https://x.com" {
		t.Fatalf("shelves = %v", got)
	}
}

func TestRenameShelfRefuses(t *testing.T) {
	path, _ := putTestShelf(t)
	if err := RenameShelf(path, "b", "a/b"); !errors.Is(err, ErrBadName) {
		t.Fatalf("invalid name: err = %v", err)
	}
	if err := RenameShelf(path, "nope", "c"); !errors.Is(err, ErrNoShelf) {
		t.Fatalf("missing shelf: err = %v", err)
	}
	if err := PutShelf(path, Shelf{Name: "c", Upstream: "https://y.com", Inject: "bearer"}, "other", false); err != nil {
		t.Fatal(err)
	}
	if err := RenameShelf(path, "b", "c"); !errors.Is(err, ErrExists) {
		t.Fatalf("existing target: err = %v", err)
	}
	wantKey(t, "b", "old")
	wantKey(t, "c", "other")
}

func TestRenameShelfStopsWhenOldKeyUnreadable(t *testing.T) {
	path, _ := putTestShelf(t)
	failWith(t, &readOldKey, func(string) (string, error) { return "", errors.New("keychain locked") })
	if err := RenameShelf(path, "b", "c"); err == nil || !strings.Contains(err.Error(), "keychain locked") {
		t.Fatalf("err = %v", err)
	}
	if _, err := ReadKey("c"); !errors.Is(err, keyring.ErrNotFound) {
		t.Fatalf("new key written: %v", err)
	}
	if got, _ := LoadShelves(path); len(got) != 1 || got[0].Name != "b" {
		t.Fatalf("shelves = %v", got)
	}
}

func TestRenameShelfWriteFailsKeepsOldState(t *testing.T) {
	path, _ := putTestShelf(t)
	failWith(t, &saveShelves, func(string, []Shelf) error { return errors.New("disk full") })
	if err := RenameShelf(path, "b", "c"); err == nil {
		t.Fatal("no error")
	}
	wantKey(t, "b", "old")
	if _, err := ReadKey("c"); !errors.Is(err, keyring.ErrNotFound) {
		t.Fatalf("new key left in keychain: %v", err)
	}
}

func TestRemoveShelf(t *testing.T) {
	path, _ := putTestShelf(t)
	if err := RemoveShelf(path, "nope"); !errors.Is(err, ErrNoShelf) {
		t.Fatalf("missing shelf: err = %v", err)
	}
	if err := RemoveShelf(path, "b"); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadKey("b"); !errors.Is(err, keyring.ErrNotFound) {
		t.Fatalf("key left in keychain: %v", err)
	}
	if got, _ := LoadShelves(path); len(got) != 0 {
		t.Fatalf("shelves = %v", got)
	}
}
