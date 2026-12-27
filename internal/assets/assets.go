// Package assets is the content-addressed asset store; sessions reference
// assets by name. Writes are atomic, and names with separators or ".." are
// rejected because they round-trip through session files.
package assets

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/whyiyhw/seek/internal/atomicfile"
)

// MaxAssetBytes caps one stored image at the API's base64/URL limit.
// Var (not const) so tests can exercise the gate cheaply.
var MaxAssetBytes = 32 << 20

var allowedExt = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".webp": "image/webp",
	".gif":  "image/gif",
}

var docExt = map[string]bool{
	".pdf": true, ".doc": true, ".docx": true,
	".ppt": true, ".pptx": true,
}

// MaxDocBytes mirrors the Files API's 100 MiB document limit; restated so this
// package stays stdlib-only. The API cannot re-download originals, so the
// local copy is the only source for re-uploads.
var MaxDocBytes = 100 << 20

// Store writes data under dir under its content-addressed name and
// returns that name. Existing content is left untouched (dedup).
func Store(dir, origName string, data []byte) (string, error) {
	ext := strings.ToLower(filepath.Ext(origName))
	if _, ok := allowedExt[ext]; !ok {
		return "", fmt.Errorf("assets: unsupported image extension %q", ext)
	}
	if len(data) > MaxAssetBytes {
		return "", fmt.Errorf("assets: %d bytes exceeds %d MiB cap", len(data), MaxAssetBytes>>20)
	}
	sum := sha256.Sum256(data)
	name := hex.EncodeToString(sum[:6]) + ext // 12 hex chars
	dst := filepath.Join(dir, name)
	if _, err := os.Stat(dst); err == nil {
		return name, nil // identical content already stored
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if err := atomicfile.Write(dst, data, 0o644); err != nil {
		return "", err
	}
	return name, nil
}

// StoreDoc writes a document under its content-addressed name and returns that
// name.
func StoreDoc(dir, origName string, data []byte) (string, error) {
	ext := strings.ToLower(filepath.Ext(origName))
	if !docExt[ext] {
		return "", fmt.Errorf("assets: unsupported document extension %q", ext)
	}
	if len(data) > MaxDocBytes {
		return "", fmt.Errorf("assets: %d bytes exceeds %d MiB document cap", len(data), MaxDocBytes>>20)
	}
	sum := sha256.Sum256(data)
	name := hex.EncodeToString(sum[:6]) + ext // 12 hex chars
	dst := filepath.Join(dir, name)
	if _, err := os.Stat(dst); err == nil {
		return name, nil // identical content already stored
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if err := atomicfile.Write(dst, data, 0o644); err != nil {
		return "", err
	}
	return name, nil
}

// Path returns the absolute path of asset within dir. The name must be
// a flat base name — session files carry asset names and must never
// become traversal vectors.
func Path(dir, asset string) (string, error) {
	// Reject both separators explicitly: filepath.Base splits only on the
	// host's, and asset names in session files are portable across OSes.
	if asset == "" || asset == "." || asset != filepath.Base(asset) ||
		strings.Contains(asset, "..") || strings.ContainsAny(asset, `/\`) {
		return "", fmt.Errorf("assets: invalid asset name %q", asset)
	}
	return filepath.Join(dir, asset), nil
}

// Load reads the asset and returns it as a data: URL ready for the image_url
// content part.
func Load(dir, asset string) (string, error) {
	p, err := Path(dir, asset)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	if len(data) > MaxAssetBytes {
		return "", fmt.Errorf("assets: %d bytes exceeds cap", len(data))
	}
	mime := allowedExt[strings.ToLower(filepath.Ext(asset))]
	if mime == "" {
		mime = "application/octet-stream"
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}

// LoadDoc returns a stored document's raw bytes, with Load's name guard and
// the document size cap.
func LoadDoc(dir, asset string) ([]byte, error) {
	p, err := Path(dir, asset)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	if len(data) > MaxDocBytes {
		return nil, fmt.Errorf("assets: %d bytes exceeds %d MiB document cap", len(data), MaxDocBytes>>20)
	}
	return data, nil
}
