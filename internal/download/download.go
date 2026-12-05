// Package download keeps the files the server fetches once, the runtime and the models, in its
// downloads folder (server/downloads/, docs/conventions/config.md). Each file is pinned to its
// source, its size and its checksum: a file whose checksum differs from its pin is never used.
package download

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"strings"
)

var (
	// ErrAbsent is returned for an artifact the folder does not hold whole.
	ErrAbsent = errors.New("DOWNLOAD_ABSENT")
	// ErrChecksum is returned when a file is not the one its pin names.
	ErrChecksum = errors.New("CHECKSUM_MISMATCH")
	// ErrTooLarge is returned when a source gives more bytes than its pin.
	ErrTooLarge = errors.New("DOWNLOAD_TOO_LARGE")
	// ErrNoEntry is returned when a zip lacks the entry an artifact names.
	ErrNoEntry = errors.New("ZIP_ENTRY_MISSING")
	// ErrInvalidArtifact is returned for an artifact that cannot be fetched safely: a path outside
	// the folder, a source that is not https, a pin without a size or a checksum.
	ErrInvalidArtifact = errors.New("INVALID_ARTIFACT")
	// ErrInsecureRedirect is returned when a source redirects a download off https.
	ErrInsecureRedirect = errors.New("INSECURE_REDIRECT")
	// ErrInvalidFolder is returned for a downloads folder that is not an absolute path, which
	// would follow the working directory of the server.
	ErrInvalidFolder = errors.New("INVALID_DOWNLOADS_FOLDER")
)

// Folder is the downloads folder of the server, an absolute path.
type Folder string

// Pin is what a file must be.
type Pin struct {
	// Size is its size in bytes.
	Size int64
	// SHA256 is its checksum, in lowercase hexadecimal.
	SHA256 string
}

// Artifact is a file the server fetches once into its downloads folder.
type Artifact struct {
	// Path is where the file lives in the folder: relative, slash-separated, such as
	// bge-m3/<revision>/model.onnx.
	Path string
	// URL is the https address the file comes from: the file itself, or the zip that holds it.
	URL string
	// Pin is what the file must be.
	Pin Pin
	// Zip is set when URL is a zip and the file one of its entries.
	Zip *Zip
}

// Zip is the archive an artifact is extracted from.
type Zip struct {
	// Pin is what the zip must be.
	Pin Pin
	// Entry is the path of the file inside the zip.
	Entry string
}

// Downloads keeps the artifacts of the server in its downloads folder.
type Downloads interface {
	// Fetch returns the path of the file of a, fetching it first when the folder does not hold it
	// whole: what it fetches is checked against its pin before it takes its place, and a file there
	// that differs from its pin is fetched again. It logs its progress, never what it fetches.
	Fetch(ctx context.Context, a Artifact) (string, error)
	// Find returns the path of the file of a when the folder holds it and it matches its pin,
	// without fetching anything: ErrAbsent when the folder lacks it, ErrChecksum when it differs.
	Find(ctx context.Context, a Artifact) (string, error)
}

// Validate refuses an artifact that cannot be fetched safely, with ErrInvalidArtifact.
func (a Artifact) Validate() error {
	if !fs.ValidPath(a.Path) || a.Path == "." {
		return fmt.Errorf("%w: path %q is not a relative path inside the folder", ErrInvalidArtifact, a.Path)
	}
	u, err := url.Parse(a.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return fmt.Errorf("%w: %s: %q is not an https address", ErrInvalidArtifact, a.Path, a.URL)
	}
	if err := a.Pin.validate(); err != nil {
		return fmt.Errorf("%w: %s: %w", ErrInvalidArtifact, a.Path, err)
	}
	if a.Zip != nil {
		if a.Zip.Entry == "" {
			return fmt.Errorf("%w: %s: no entry named in its zip", ErrInvalidArtifact, a.Path)
		}
		if err := a.Zip.Pin.validate(); err != nil {
			return fmt.Errorf("%w: %s: its zip: %w", ErrInvalidArtifact, a.Path, err)
		}
	}
	return nil
}

func (p Pin) validate() error {
	if p.Size <= 0 {
		return errors.New("no size pinned")
	}
	if b, err := hex.DecodeString(p.SHA256); err != nil || len(b) != 32 || strings.ToLower(p.SHA256) != p.SHA256 {
		return fmt.Errorf("%q is not a sha256 in lowercase hexadecimal", p.SHA256)
	}
	return nil
}
