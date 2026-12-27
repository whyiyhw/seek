package config

// Read-modify-write over config.json as a raw JSON object: a Load then Save
// round-trip would silently delete every key the Config struct has no field
// for.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/whyiyhw/seek/internal/atomicfile"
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

// An absent or empty file yields an empty object (Save's "fresh install"
// semantics); a file that is valid JSON of the wrong shape (array, scalar) is
// a parse error the user must investigate rather than something we overwrite.
func loadRawAt(path string) (map[string]json.RawMessage, error) {
	obj := map[string]json.RawMessage{}
	data, err := atomicfile.ReadFile(path)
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

// Uniquely named 0600 temp then rename: a fixed "<path>.tmp" lets two seek
// processes interleave bytes.
func writeAtomic(path string, data []byte) error {
	if err := atomicfile.Write(path, data, 0o600); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	return nil
}
