// File ids expire (1 h to 30 days), so parts are re-uploaded from the local
// asset at send time. An upload is a billed parse, hence the in-memory cache.
package deepseek

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// FileLoader loads a persisted asset's raw bytes. The asset name doubles
// as the upload filename — content-addressed names keep their extension
// (internal/assets.StoreDoc appends it), and the server sniffs the
// format off that extension — so the loader returns bytes only.
type FileLoader func(asset string) (data []byte, err error)

// FileUploader is the one-method Files-API surface ResolveFiles needs
// for lazy / expiry re-uploads; *Client satisfies it, so tests fake it
// without HTTP.
type FileUploader interface {
	UploadFile(ctx context.Context, req *FileUploadRequest) (*FileObject, error)
}

// FileResolver materialises Asset references into live file ids at send time;
// use one per session, as its cache is per process.
type FileResolver struct {
	Load   FileLoader   // nil → assets unavailable: expired/unuploaded parts degrade to notes
	Upload FileUploader // nil → no Files API on this lane: same degradation

	// Now is the clock expiry checks read. nil → time.Now. A seam so
	// tests can pin "this id expired" without sleeping.
	Now func() time.Time

	mu    sync.Mutex
	cache map[string]fileRef // fileCacheKey(asset,purpose) → newest known upload
}

// fileRef is one cached upload: the id, the parse purpose it was made
// with, and when it dies (0 = permanent).
type fileRef struct {
	id        string
	purpose   string
	expiresAt int64
}

// NewFileResolver builds a resolver around a loader and an uploader.
// Both may be nil (see the field docs); cmd/seek passes the project
// asset store's reader and its *deepseek.Client.
func NewFileResolver(load FileLoader, up FileUploader) *FileResolver {
	return &FileResolver{Load: load, Upload: up}
}

// ResolveFiles returns a request copy with a live file id in every part.
// Upload failures never abort: the part is dropped with an in-band note.
// History keeps the durable form.
func ResolveFiles(ctx context.Context, msgs []Message, r *FileResolver) []Message {
	has := false
	for _, m := range msgs {
		if len(m.Files) > 0 {
			has = true
			break
		}
	}
	if !has {
		return msgs
	}
	now := time.Now()
	if r != nil && r.Now != nil {
		now = r.Now()
	}
	out := make([]Message, len(msgs))
	for i, m := range msgs {
		if len(m.Files) == 0 {
			out[i] = m
			continue
		}
		parts := make([]FilePart, 0, len(m.Files))
		for _, p := range m.Files {
			ref, ok := r.live(p, now) // cache hit or unchanged live id
			if !ok {
				var err error
				ref, err = r.upload(ctx, p)
				if err != nil {
					m.Content += fileResolveNote(p.Asset, err.Error())
					continue
				}
			}
			np := p
			np.FileID = ref.id
			np.ExpiresAt = ref.expiresAt
			np.Purpose = ref.purpose
			parts = append(parts, np)
		}
		if len(parts) == 0 {
			m.Files = nil
		} else {
			m.Files = parts
		}
		out[i] = m
	}
	return out
}

// live answers "can this part go on the wire as-is, or is a cached
// newer upload available?". Returned bool false means "must upload".
func (r *FileResolver) live(p FilePart, now time.Time) (fileRef, bool) {
	if r == nil {
		// Defensive: no resolver wired. A live id is still sendable —
		// the wire only needs file_id — but nothing can be healed.
		if p.FileID != "" && !expiredUnix(p.ExpiresAt, now) {
			return fileRef{id: p.FileID, purpose: p.Purpose, expiresAt: p.ExpiresAt}, true
		}
		return fileRef{}, false
	}
	if p.FileID != "" && !expiredUnix(p.ExpiresAt, now) {
		return fileRef{id: p.FileID, purpose: p.Purpose, expiresAt: p.ExpiresAt}, true
	}
	if p.Asset == "" {
		return fileRef{}, false
	}
	key := fileCacheKey(p.Asset, p.Purpose)
	r.mu.Lock()
	defer r.mu.Unlock()
	if ref, ok := r.cache[key]; ok && !expiredUnix(ref.expiresAt, now) {
		return ref, true
	}
	return fileRef{}, false
}

// upload re-uploads a part's asset and caches the result. Every failure
// mode here becomes an in-band note at the call site.
func (r *FileResolver) upload(ctx context.Context, p FilePart) (fileRef, error) {
	if r == nil {
		return fileRef{}, errors.New("no file resolver wired")
	}
	if p.Asset == "" {
		return fileRef{}, errors.New("file part has neither a live file_id nor an asset to re-upload")
	}
	if r.Upload == nil || r.Load == nil {
		return fileRef{}, errors.New("no Files API upload path on this lane")
	}
	data, err := r.Load(p.Asset)
	if err != nil {
		return fileRef{}, err
	}
	purpose := p.Purpose
	if purpose == "" {
		purpose = PurposeTextRecognition // legacy parts: text was F3's default
	}
	fo, err := r.Upload.UploadFile(ctx, &FileUploadRequest{
		Filename: p.Asset,
		Data:     data,
		Purpose:  purpose,
	})
	if err != nil {
		return fileRef{}, err
	}
	if fo == nil || fo.ID == "" {
		return fileRef{}, errors.New("upload returned no file id")
	}
	ref := fileRef{id: fo.ID, purpose: purpose, expiresAt: fo.ExpiresAt}
	r.mu.Lock()
	if r.cache == nil {
		r.cache = make(map[string]fileRef)
	}
	r.cache[fileCacheKey(p.Asset, purpose)] = ref
	r.mu.Unlock()
	return ref, nil
}

// Keyed by purpose too: parsing one asset with another purpose yields a
// different document.
func fileCacheKey(asset, purpose string) string {
	if purpose == "" {
		purpose = PurposeTextRecognition
	}
	return asset + "\x00" + purpose
}

// expiredUnix reports whether a recorded expiry has passed. 0/absent
// means "no expiry advertised" (permanent) — never expired.
func expiredUnix(expiresAt int64, now time.Time) bool {
	return expiresAt > 0 && now.Unix() >= expiresAt
}

func fileResolveNote(asset, why string) string {
	name := asset
	if name == "" {
		name = "?"
	}
	return fmt.Sprintf("\n\n[file: %s — 附件不可用: %s]", name, why)
}

// WithoutFiles returns a copy of msgs with Files cleared, for side-channel
// calls (Summarise / compact); markers in Content remain.
func WithoutFiles(msgs []Message) []Message {
	has := false
	for _, m := range msgs {
		if len(m.Files) > 0 {
			has = true
			break
		}
	}
	if !has {
		return msgs
	}
	out := make([]Message, len(msgs))
	for i, m := range msgs {
		m.Files = nil
		out[i] = m
	}
	return out
}

// A local map, not mime.TypeByExtension: the OS mime database is empty on
// clean Windows installs.
var fileMediaByExt = map[string]string{
	".pdf":  "application/pdf",
	".doc":  "application/msword",
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".ppt":  "application/vnd.ms-powerpoint",
	".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
}

// FileMediaType maps a document filename (or bare extension) to its MIME type;
// unknown extensions get application/octet-stream.
func FileMediaType(name string) string {
	if mt, ok := fileMediaByExt[strings.ToLower(filepath.Ext(name))]; ok {
		return mt
	}
	return "application/octet-stream"
}

// ResolveFileData materialises each file Asset into a data: URL on a request
// copy (second-tier form); load failures drop the part with an in-band note.
func ResolveFileData(msgs []Message, load FileLoader) []Message {
	has := false
	for _, m := range msgs {
		if len(m.Files) > 0 {
			has = true
			break
		}
	}
	if !has {
		return msgs
	}
	out := make([]Message, len(msgs))
	for i, m := range msgs {
		if len(m.Files) == 0 {
			out[i] = m
			continue
		}
		parts := make([]FilePart, 0, len(m.Files))
		for _, p := range m.Files {
			if p.Data != "" {
				parts = append(parts, p)
				continue
			}
			if p.Asset == "" {
				m.Content += fileResolveNote(p.Asset, "file part has no asset to materialise")
				continue
			}
			if load == nil {
				m.Content += fileResolveNote(p.Asset, "no file loader wired")
				continue
			}
			data, err := load(p.Asset)
			if err != nil {
				m.Content += fileResolveNote(p.Asset, err.Error())
				continue
			}
			np := p
			np.Data = "data:" + FileMediaType(p.Asset) + ";base64," + base64.StdEncoding.EncodeToString(data)
			parts = append(parts, np)
		}
		if len(parts) == 0 {
			m.Files = nil
		} else {
			m.Files = parts
		}
		out[i] = m
	}
	return out
}
