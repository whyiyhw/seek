package config

// The raw write face (card c_rek5gq): a read-modify-write over
// config.json's TOP-LEVEL JSON OBJECT, touched by the web settings
// panel's `settings/set` method.
//
// WHY RAW AND NOT Load→Save
//
// Config is a projection of the file, not the file. `Load` unmarshals
// into the Config struct, so every key this version has no field for —
// a user's hand-written knob, a key a LATER seek version wrote, a
// section that was retired but whose file entry the user still keeps —
// is invisible to it. Round-tripping Load→mutate→Save would therefore
// silently delete them: json.Marshal only emits struct fields. This is
// the exact failure the write face must not have, so the write path
// reads the file as map[string]json.RawMessage, changes only the keys
// it was asked to change, and writes the map back. Unknown keys survive
// as VALUES (the file is re-serialised whole, so key order and the
// original indent normalise — that is the same shape Save already
// produces, and the loader never cared).
//
// The atomic-write discipline is NOT re-implemented here: writeAtomic
// is the one tmp+rename-0600 body, and Save uses it too.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// rawWriteMu serialises whole read-modify-write cycles inside this
// process. Two settings/set calls racing (two tabs, or a script and the
// page) would otherwise both load the pre-call file and the later
// rename would drop the earlier call's key. Cross-process races are
// still last-writer-wins — config.json has a single interactive writer
// in practice, and the alternative (a lock file) is a mechanism this
// card's budget explicitly rules out.
var rawWriteMu sync.Mutex

// UpdateRaw runs fn against the file's raw top-level object and writes
// the result back atomically. fn's error (or a load error) aborts the
// write: the file is left byte-for-byte untouched, which is what lets
// a caller validate inside the callback and still answer "nothing was
// written".
//
// A missing file is the fresh-install state, not an error: fn sees an
// empty object and the write creates the file (0600, parent dirs made
// — Save's posture).
func UpdateRaw(fn func(obj map[string]json.RawMessage) error) error {
	rawWriteMu.Lock()
	defer rawWriteMu.Unlock()

	path, err := Path()
	if err != nil {
		return err
	}
	obj, err := loadRawAt(path)
	if err != nil {
		return err
	}
	if err := fn(obj); err != nil {
		return err
	}
	return saveRawAt(path, obj)
}

// loadRawAt reads path as a JSON object. An absent or empty file yields
// an empty object (Save's "fresh install" semantics); a file that is
// valid JSON of the wrong shape (array, scalar) is a parse error the
// user must investigate rather than something we overwrite.
func loadRawAt(path string) (map[string]json.RawMessage, error) {
	obj := map[string]json.RawMessage{}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return obj, nil
	}
	if err != nil {
		return nil, fmt.Errorf("config: read %s: %w", path, err)
	}
	if strings.TrimSpace(string(data)) == "" {
		return obj, nil
	}
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, fmt.Errorf("config: parse %s: %w", path, err)
	}
	if obj == nil { // a literal `null` file
		obj = map[string]json.RawMessage{}
	}
	return obj, nil
}

// saveRawAt marshals obj (the same MarshalIndent shape Save writes) and
// hands it to the shared atomic writer.
func saveRawAt(path string, obj map[string]json.RawMessage) error {
	if obj == nil {
		obj = map[string]json.RawMessage{}
	}
	data, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return fmt.Errorf("config: encode: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("config: mkdir %s: %w", filepath.Dir(path), err)
	}
	return writeAtomic(path, data)
}

// writeAtomic is the one atomic-write body for config.json: tmp file at
// 0600, then rename over the target (atomic within a filesystem on
// POSIX; os.Rename maps onto ReplaceFile on Windows, where rename over
// an existing target would otherwise fail). Save and saveRawAt both
// call it — a second implementation would be a second thing to keep
// 0600-correct.
func writeAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("config: write tmp %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("config: rename %s: %w", path, err)
	}
	return nil
}
