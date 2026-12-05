package download

import (
	"maps"
	"slices"
	"strings"
	"sync"
)

// Progress is how far the fetch of a file stands.
type Progress struct {
	// Path is the file fetched, in the folder: the zip of an artifact extracted from one.
	Path string
	// Done is the bytes the folder holds of it so far; Total, the bytes of its pin.
	Done, Total int64
}

// Fetches keeps how far the fetches of the downloads running now stand, for the status of the
// server: the first fetch of the model and of its runtime takes minutes. Its methods are safe for
// concurrent use; a nil Fetches keeps nothing.
type Fetches struct {
	mu      sync.Mutex
	running map[string]Progress
}

// NewFetches returns Fetches that keep nothing yet.
func NewFetches() *Fetches {
	return &Fetches{running: map[string]Progress{}}
}

// Report keeps how far the fetch of p.Path stands, until End.
func (f *Fetches) Report(p Progress) {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.running[p.Path] = p
}

// End forgets the fetch of path, which is over, whether it succeeded or not.
func (f *Fetches) End(path string) {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.running, path)
}

// Running returns the fetches running now, by path.
func (f *Fetches) Running() []Progress {
	if f == nil {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.SortedFunc(maps.Values(f.running), func(a, b Progress) int { return strings.Compare(a.Path, b.Path) })
}
