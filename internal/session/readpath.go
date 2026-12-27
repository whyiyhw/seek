// The writing seek subprocess is a separate process, so these readers take no
// locks; a torn trailing line mid-append is skipped.

package session

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// NewStoreAt returns a Store rooted at an explicit directory (created if
// missing).
func NewStoreAt(dir string) (*Store, error) {
	if dir == "" {
		return nil, errors.New("session: NewStoreAt empty dir")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("session: mkdir %q: %w", dir, err)
	}
	return &Store{dir: dir}, nil
}

// path joins the store dir with <id>.jsonl after applying the same id
// rule Load uses — one rule for every reader, and callers above the
// store (e.g. the RPC methods) can pre-validate with it so a traversal
// attempt never becomes a filesystem error.
func (s *Store) path(id string) (string, error) {
	if id == "" {
		return "", errors.New("session: empty id")
	}
	if strings.ContainsAny(id, "/\\.") {
		return "", fmt.Errorf("session: invalid id %q", id)
	}
	return filepath.Join(s.dir, id+".jsonl"), nil
}

// LoadHeader reads only line 1 (the header object) of session id's JSONL;
// Messages stay nil. The cheap metadata read behind asset-plane session/get:
// the whole file may be mid-append by another process, but the header line
// predates every message append, so a torn tail never reaches this reader.
func (s *Store) LoadHeader(id string) (*Session, error) {
	path, err := s.path(id)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("session: open %s.jsonl: %w", id, err)
	}
	defer f.Close()
	var sess Session
	if err := json.NewDecoder(f).Decode(&sess); err != nil {
		return nil, fmt.Errorf("session: decode header %s: %w", id, err)
	}
	sess.Messages = nil
	return &sess, nil
}

// ReadMessagesPage returns up to limit messages of session id starting at
// message index offset (message 0 is file line 2), as raw JSON — bytes
// verbatim from the file, unknown fields included — plus whether at least one
// more complete message exists past the returned page. Together with a cursor
// of "offset just past the returned page" this is a pagination stable under
// appends: line offsets never shift when lines are only added.
//
// Tail semantics (the §3.3 caveat, made concrete): a trailing chunk WITHOUT
// '\n' is an append in progress — skipped unless its bytes already form
// complete JSON (a write torn exactly after the closing brace is a whole
// message; including it now and after the '\n' arrives gives the same index,
// so either choice is stable). A COMPLETE line that is not valid JSON is
// corruption and errors, the same posture as Load.
func (s *Store) ReadMessagesPage(id string, offset, limit int) ([]json.RawMessage, bool, error) {
	if offset < 0 || limit <= 0 {
		return nil, false, fmt.Errorf("session: ReadMessagesPage offset=%d limit=%d: want offset>=0, limit>0", offset, limit)
	}
	path, err := s.path(id)
	if err != nil {
		return nil, false, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false, fmt.Errorf("session: open %s.jsonl: %w", id, err)
	}
	defer f.Close()

	r := bufio.NewReaderSize(f, 64<<10)
	var page []json.RawMessage
	more := false
	first := true // line 1 is the header
	idx := -1
	for {
		line, rerr := r.ReadBytes('\n')
		if rerr != nil && rerr != io.EOF {
			return nil, false, fmt.Errorf("session: read %s.jsonl: %w", id, rerr)
		}
		if first {
			first = false
			if rerr == io.EOF {
				break // empty file or torn header: nothing to page
			}
			continue
		}
		trimmed := bytes.TrimSuffix(line, []byte{'\n'})
		if len(trimmed) == 0 {
			if rerr == io.EOF {
				break
			}
			continue // blank line
		}
		if !json.Valid(trimmed) {
			if rerr == io.EOF {
				break // torn append tail: skip; the next call sees it whole
			}
			return nil, false, fmt.Errorf("session: corrupt message line %d in %s.jsonl", idx+3, id)
		}
		idx++
		if idx < offset {
			if rerr == io.EOF {
				break
			}
			continue
		}
		if len(page) == limit {
			more = true
			break // one complete line past the page is all "more" means
		}
		page = append(page, json.RawMessage(trimmed))
		if rerr == io.EOF {
			break
		}
	}
	return page, more, nil
}
