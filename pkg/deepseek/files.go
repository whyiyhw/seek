// Files API (POST /files) and document parts on chat messages. The upload is
// the parse, billed per page: a returned ID is already queryable.
package deepseek

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
)

// endpointFiles is the Files API path (api-docs.deepseek.com
// /guides/files_api). Unversioned like chat's /chat/completions — the
// /v1 prefix belongs to the tools family only.
const endpointFiles = "/files"

// Upload limit: 100 MiB / 1000 pages. Document-count limits are left to the
// server.
const FileMaxBytes = 100 << 20

// Upload purposes. user_data is free but 400s on PDF/Word/PPT;
// text_recognition is the seek default; rich adds figures at extra input
// tokens.
const (
	PurposeUserData              = "user_data"
	PurposeTextRecognition       = "text_recognition"
	PurposeRichLayoutRecognition = "rich_layout_recognition"
)

// validPurposes is the closed set the API documents. A purpose outside
// it is a certain 400 — one of the few things the client can judge
// with certainty before spending an upload.
var validPurposes = map[string]bool{
	PurposeUserData:              true,
	PurposeTextRecognition:       true,
	PurposeRichLayoutRecognition: true,
}

// FilePart is one document on a user message: Asset is the durable local copy,
// FileID the sendable form; everything but FileID is persistence only and
// never reaches the wire.
type FilePart struct {
	Asset     string `json:"asset,omitempty"`
	FileID    string `json:"file_id,omitempty"`
	ExpiresAt int64  `json:"expires_at,omitempty"` // unix seconds; 0 = permanent / unknown
	Purpose   string `json:"purpose,omitempty"`    // Purpose* const; "" = text_recognition (legacy parts)

	Pages          int  `json:"pages,omitempty"`     // pages the upload claimed (reported or estimated)
	PagesEstimated bool `json:"pages_est,omitempty"` // true = Pages is the size estimate, not a server reading
	// Data is the second-tier sendable form, a data: URL set only on the
	// request copy; it never reaches session JSONL or the DeepSeek wire.
	Data string `json:"data,omitempty"`
}

// FileObject is the POST /files response. The live API sends neither PageCount
// nor ExpiresAt (docs/pitfalls.md), so treat 0 as "not reported".
type FileObject struct {
	ID        string `json:"id"` // "file-api-…" form
	Object    string `json:"object"`
	Bytes     int64  `json:"bytes"`
	CreatedAt int64  `json:"created_at"` // Unix seconds
	Filename  string `json:"filename"`
	Purpose   string `json:"purpose"`

	PageCount int   `json:"page_count,omitempty"` // documented, never actually sent — 0 means "not reported"
	ExpiresAt int64 `json:"expires_at,omitempty"` // Unix seconds; 0/absent = permanent
}

// FileUploadRequest is one document to upload and parse.
type FileUploadRequest struct {
	// Filename rides the multipart file part's filename attribute — the
	// server's extension sniffing keys off it, so it must carry a real
	// extension (.pdf/.doc(x)/.ppt(x) for recognition purposes).
	Filename string
	// Data is the complete file body.
	Data []byte
	// Purpose is one of the Purpose* constants.
	Purpose string
}

// UploadFile POSTs one document and returns the parsed FileObject. Transient
// failures (5xx, 429, transport) retry once via the same retryCall policy as
// Chat / ASR; other 4xx (bad purpose, oversize, user_data'd PDF, auth) fail
// fast. Only a 2xx counts as billable — "a parse ran", never "an upload was
// attempted".
func (c *Client) UploadFile(ctx context.Context, req *FileUploadRequest) (*FileObject, error) {
	if req == nil {
		return nil, errors.New("deepseek: nil file upload request")
	}
	if req.Filename == "" {
		return nil, errors.New("deepseek: file upload filename is empty")
	}
	if len(req.Data) == 0 {
		return nil, errors.New("deepseek: file upload data is empty")
	}
	if len(req.Data) > FileMaxBytes {
		return nil, fmt.Errorf("deepseek: file upload must be ≤%d MiB, got %d bytes", FileMaxBytes>>20, len(req.Data))
	}
	if !validPurposes[req.Purpose] {
		return nil, fmt.Errorf("deepseek: file upload purpose %q is not one of %s/%s/%s",
			req.Purpose, PurposeUserData, PurposeTextRecognition, PurposeRichLayoutRecognition)
	}

	return retryCall(ctx, func() (*FileObject, error) {
		resp, err := c.doUploadFile(ctx, req)
		if err != nil {
			return nil, err
		}
		defer func() { _ = resp.Body.Close() }()

		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, fmt.Errorf("deepseek: read file upload response: %w", err)
		}
		if resp.StatusCode/100 != 2 {
			return nil, parseAPIError(resp.StatusCode, body)
		}

		out := &FileObject{}
		if err := json.Unmarshal(body, out); err != nil {
			return nil, fmt.Errorf("deepseek: decode file upload response: %w", err)
		}
		return out, nil
	})
}

// doUploadFile POSTs the document as a two-field multipart form. FIELD ORDER
// IS LOAD-BEARING: the API rejects requests whose `purpose` part comes after
// `file` (PRD §1.2), and multipart.Writer emits parts in write order — purpose
// first, always.
func (c *Client) doUploadFile(ctx context.Context, req *FileUploadRequest) (*http.Response, error) {
	if c.apiKey == "" {
		return nil, errors.New("deepseek: missing api key (set DEEPSEEK_API_KEY)")
	}

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := w.WriteField("purpose", req.Purpose); err != nil {
		return nil, fmt.Errorf("deepseek: build file upload multipart: %w", err)
	}
	fw, err := w.CreateFormFile("file", req.Filename)
	if err != nil {
		return nil, fmt.Errorf("deepseek: build file upload multipart: %w", err)
	}
	if _, err := fw.Write(req.Data); err != nil {
		return nil, fmt.Errorf("deepseek: build file upload multipart: %w", err)
	}
	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("deepseek: build file upload multipart: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+endpointFiles, &buf)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", w.FormDataContentType())
	httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.http.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("deepseek: http: %w", err)
	}
	return resp, nil
}
