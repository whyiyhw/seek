package routines

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
)

// Values are literal (quotes stripped, no escapes), last duplicate wins, a
// missing file returns (nil, nil). Bad syntax is an error: silently dropping a
// line causes mis-priced or auth-failing ticks.
func LoadEnvFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("routines: open env file %s: %w", path, err)
	}
	defer f.Close()

	out := make(map[string]string)
	sc := bufio.NewScanner(f)
	lineNum := 0
	for sc.Scan() {
		lineNum++
		raw := sc.Text()
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		before, after, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("routines: env file %s:%d missing '=' in %q", path, lineNum, raw)
		}
		key := strings.TrimSpace(before)
		if key == "" {
			return nil, fmt.Errorf("routines: env file %s:%d empty key in %q", path, lineNum, raw)
		}
		val := after
		// Strip wrapping quotes if balanced. Unbalanced quotes are
		// left as literal — a value containing a stray `"` should
		// stay queryable in the child process.
		if n := len(val); n >= 2 {
			first, last := val[0], val[n-1]
			if (first == '"' && last == '"') || (first == '\'' && last == '\'') {
				val = val[1 : n-1]
			}
		}
		out[key] = val
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("routines: read env file %s: %w", path, err)
	}
	return out, nil
}

// exec.Cmd takes the last duplicate key, so appending overrides base. Keys are
// sorted so the result is byte-stable.
func MergeEnv(base []string, overlay map[string]string) []string {
	if len(overlay) == 0 {
		out := make([]string, len(base))
		copy(out, base)
		return out
	}
	out := make([]string, 0, len(base)+len(overlay))
	out = append(out, base...)
	// Deterministic order: sort keys for byte-stable cmd.Env. Cheap
	// (overlay rarely > 10 entries) and makes test assertions easy.
	keys := make([]string, 0, len(overlay))
	for k := range overlay {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		out = append(out, k+"="+overlay[k])
	}
	return out
}
