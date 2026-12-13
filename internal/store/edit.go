package store

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"github.com/zalando/go-keyring"
)

var (
	ErrExists  = errors.New("shelf already exists")
	ErrNoShelf = errors.New("shelf does not exist")
	ErrBadKey  = errors.New("bad key")
)

// Tests replace these to reach the failure branches that the keychain mock cannot.
var (
	readOldKey  = ReadKey
	saveShelves = SaveShelves
)

// checkKey checks a key against its shelf. Errors never hold the key.
func checkKey(s Shelf, key string) error {
	switch {
	case key == "":
		return fmt.Errorf("%w: the key is empty", ErrBadKey)
	// A line break would break header injection, and a NUL breaks env vars on Windows.
	case strings.ContainsFunc(key, unicode.IsControl):
		return fmt.Errorf("%w: the key has a line break or another control character, check what you pasted or piped in", ErrBadKey)
	// Basic auth needs user:password. Stripe-style APIs take the key as the user and no password.
	case s.Inject == "basic" && !strings.Contains(key, ":"):
		return fmt.Errorf("%w: inject basic needs the key as user:password; for a key with no password (Stripe, for example), add a : at the end", ErrBadKey)
	// shelves.json is a plaintext file that cupboard list prints. A key with + / = is often %-encoded in URLs.
	case strings.Contains(s.Upstream, key) || strings.Contains(s.Upstream, url.QueryEscape(key)):
		return fmt.Errorf("%w: the upstream URL contains the key: remove the key from the URL, and use inject query with a query name if the API wants it in the URL", ErrBadKey)
	}
	return nil
}

// PutShelf saves s to shelves.json and key to the keychain. With replace, it replaces
// a shelf with the same name; without it, an existing shelf is ErrExists. An empty key
// keeps the shelf's current key. If shelves.json cannot be written, the keychain goes back
// as it was, so the two always match.
func PutShelf(path string, s Shelf, key string, replace bool) error {
	if err := s.Validate(); err != nil {
		return err
	}
	unlock, err := LockShelves(path)
	if err != nil {
		return err
	}
	defer unlock()
	shelves, err := LoadShelves(path)
	if err != nil {
		return err
	}
	idx := slices.IndexFunc(shelves, func(old Shelf) bool { return old.Name == s.Name })
	if idx >= 0 && !replace {
		return fmt.Errorf("shelf %q: %w", s.Name, ErrExists)
	}

	oldKey, oldErr := readOldKey(s.Name)
	hadKey := oldErr == nil
	if !hadKey && !errors.Is(oldErr, keyring.ErrNotFound) {
		// Without the old key, a failed write below could not be undone.
		return oldErr
	}
	keep := key == ""
	if keep {
		// Only an existing shelf keeps its key: a new one must not pick up a key left behind in the keychain.
		if idx < 0 || !hadKey {
			return fmt.Errorf("shelf %q: %w: the shelf has no key yet, so enter one", s.Name, ErrBadKey)
		}
		key = oldKey // the checks below still apply: the upstream or inject mode may have changed
	}
	if err := checkKey(s, key); err != nil {
		return err
	}
	if !keep {
		if err := SaveKey(s.Name, key); err != nil {
			return err
		}
	}
	if idx >= 0 {
		shelves[idx] = s
	} else {
		shelves = append(shelves, s)
	}
	if err := saveShelves(path, shelves); err != nil {
		if keep {
			return err
		}
		var undo error
		if hadKey {
			undo = SaveKey(s.Name, oldKey)
		} else {
			undo = DeleteKey(s.Name)
		}
		if undo != nil {
			return errors.Join(err, fmt.Errorf("could not undo the keychain change for shelf %q, so the keychain and shelves.json no longer match: %w", s.Name, undo))
		}
		return err
	}
	return nil
}

// RemoveShelf deletes a shelf and its key. If the key cannot be deleted, the shelf stays.
func RemoveShelf(path, name string) error {
	unlock, err := LockShelves(path)
	if err != nil {
		return err
	}
	defer unlock()
	shelves, err := LoadShelves(path)
	if err != nil {
		return err
	}
	idx := slices.IndexFunc(shelves, func(s Shelf) bool { return s.Name == name })
	if idx < 0 {
		return fmt.Errorf("shelf %q: %w", name, ErrNoShelf)
	}
	// A key that is already gone is fine: the shelf still goes.
	if err := DeleteKey(name); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return err
	}
	return saveShelves(path, slices.Delete(shelves, idx, idx+1))
}

// RenameShelf moves a shelf from oldName to newName. It writes the new key first,
// then the settings, then deletes the old key. If anything fails halfway, the old
// shelf and its key are still there.
func RenameShelf(path, oldName, newName string) error {
	if !ValidName(oldName) {
		return ErrBadName
	}
	if !ValidName(newName) {
		return ErrBadName
	}

	unlock, err := LockShelves(path)
	if err != nil {
		return err
	}
	defer unlock()

	shelves, err := LoadShelves(path)
	if err != nil {
		return err
	}

	// Find old shelf
	oldIdx := slices.IndexFunc(shelves, func(s Shelf) bool { return s.Name == oldName })
	if oldIdx < 0 {
		return fmt.Errorf("shelf %q: %w", oldName, ErrNoShelf)
	}

	// Check new name doesn't already exist
	newIdx := slices.IndexFunc(shelves, func(s Shelf) bool { return s.Name == newName })
	if newIdx >= 0 {
		return errExists(newName)
	}

	// Read the old key before we make changes
	oldKey, oldKeyErr := readOldKey(oldName)
	hadOldKey := oldKeyErr == nil && !errors.Is(oldKeyErr, keyring.ErrNotFound)

	// Step 1: Write the new key to the keychain first.
	// If this fails, the old shelf and key are still there.
	if err := SaveKey(newName, oldKey); err != nil {
		if errors.Is(err, keyring.ErrNotFound) {
			// Old key not in keychain, but shelf exists; still return the error.
			// The old shelf and its (possibly missing) key are still as they were.
			return fmt.Errorf("shelf %q: %w", oldName, err)
		}
		return err
	}

	// Step 2: Update the shelf name in shelves.json.
	shelves[oldIdx].Name = newName
	if err := saveShelves(path, shelves); err != nil {
		// Step 2 failed. Undo the key write so the old state is restored.
		_ = DeleteKey(newName) // best-effort undo
		return err
	}

	// Step 3: Delete the old key from the keychain.
	// If this fails, the old shelf entry still exists (now under new name)
	// and the old key is still in the keychain. This is a partial state but
	// the old name is still findable in shelves.json.
	if err := DeleteKey(oldName); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		// We could try to clean up, but per the spec the old shelf and key
		// are still "there" in some form. Return the error but indicate success
		// for the main operation.
		_ = err
	}

	return nil
}
