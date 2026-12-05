// Package https fetches the artifacts of the downloads folder over https. Each file is written to a
// temporary file next to its place (<path>.part), resumed with a Range request after a crash or a
// cut connection, checked against its pin, synced, then renamed into place: the place of an
// artifact only ever holds a whole file. An artifact extracted from a zip has its zip fetched the
// same way (<path>.zip), its entry extracted the same way, then the zip removed.
package https

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/hubloo/remember/internal/download"
)

// DefaultStall is how long a download may receive nothing before it is given up.
const DefaultStall = time.Minute

// Options tune the downloads; the zero value of a field takes its default.
type Options struct {
	// Client fetches the files; nil is a client that bounds the connection and the wait for an
	// answer, never the whole download, which takes minutes for a model. Either way, a redirect off
	// https is refused.
	Client *http.Client
	// Stall is how long a download may receive nothing before it is given up; DefaultStall when
	// zero.
	Stall time.Duration
	// Fetches is told how far each fetch stands, for the status of the server; nil tells nothing.
	Fetches *download.Fetches
}

type downloads struct {
	folder  string
	client  *http.Client
	stall   time.Duration
	fetches *download.Fetches
	log     zerolog.Logger

	mu sync.Mutex
	// locks holds one token per path being fetched, so that two fetches of one artifact download it
	// once.
	locks map[string]chan struct{}
}

// NewDownloads returns the Downloads that keep their artifacts in folder, an absolute path.
func NewDownloads(folder download.Folder, log zerolog.Logger, o Options) (download.Downloads, error) {
	if !filepath.IsAbs(string(folder)) {
		return nil, fmt.Errorf("%w: %q is not an absolute path", download.ErrInvalidFolder, folder)
	}
	client := o.Client
	if client == nil {
		client = defaultClient()
	}
	d := &downloads{
		folder: filepath.Clean(string(folder)), client: httpsOnly(client), stall: o.Stall, fetches: o.Fetches,
		log: log, locks: map[string]chan struct{}{},
	}
	if d.stall <= 0 {
		d.stall = DefaultStall
	}
	return d, nil
}

// maxRedirects is the bound net/http puts on the redirects of a request, kept for a client
// without a policy of its own.
const maxRedirects = 10

// httpsOnly returns a shallow copy of client that refuses a redirect off https: the pin of a source
// is an https address, and a redirect to plain http would hand the download to anyone on the way.
// The policy of client, or the bound of net/http without one, applies after that.
func httpsOnly(client *http.Client) *http.Client {
	c := *client
	policy := client.CheckRedirect
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" {
			return fmt.Errorf("%w: to %s://%s", download.ErrInsecureRedirect, req.URL.Scheme, req.URL.Host)
		}
		if policy != nil {
			return policy(req, via)
		}
		if len(via) >= maxRedirects {
			return fmt.Errorf("stopped after %d redirects", maxRedirects)
		}
		return nil
	}
	return &c
}

// defaultClient goes straight to the source: a proxy of the environment would be read from
// variables that are not Remember's own (docs/conventions/config.md).
func defaultClient() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	t.ResponseHeaderTimeout = time.Minute
	return &http.Client{Transport: t}
}

// The suffixes of the files that stand next to the place of an artifact until it is whole.
const (
	partSuffix = ".part"
	zipSuffix  = ".zip"
)

func (d *downloads) place(rel string) string {
	return filepath.Join(d.folder, filepath.FromSlash(rel))
}

func (d *downloads) Find(ctx context.Context, a download.Artifact) (string, error) {
	if err := a.Validate(); err != nil {
		return "", err
	}
	place := d.place(a.Path)
	if err := verify(ctx, place, a.Pin); err != nil {
		return "", fmt.Errorf("find %s: %w", a.Path, err)
	}
	return place, nil
}

func (d *downloads) Fetch(ctx context.Context, a download.Artifact) (string, error) {
	if err := a.Validate(); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", fmt.Errorf("fetch %s: %w", a.Path, err)
	}
	unlock, err := d.lock(ctx, a.Path)
	if err != nil {
		return "", fmt.Errorf("fetch %s: %w", a.Path, err)
	}
	defer unlock()
	place := d.place(a.Path)
	whole, err := d.check(ctx, a.Path, a.Pin)
	if err != nil {
		return "", fmt.Errorf("fetch %s: %w", a.Path, err)
	}
	if whole {
		d.leftovers(a.Path)
		return place, nil
	}
	if a.Zip == nil {
		err = d.fetchFile(ctx, a.Path, a.URL, a.Pin)
	} else {
		err = d.fetchEntry(ctx, a)
	}
	if err != nil {
		return "", fmt.Errorf("fetch %s: %w", a.Path, err)
	}
	return place, nil
}

// leftovers removes what a fetch of rel that never finished left next to its place, which holds
// the whole file now: the part of the file, and the zip of an artifact extracted from one and its
// part. What it cannot remove only takes room: it is logged, and the fetch goes on.
func (d *downloads) leftovers(rel string) {
	place := d.place(rel)
	for _, left := range []string{place + partSuffix, place + zipSuffix, place + zipSuffix + partSuffix} {
		if err := os.Remove(left); err != nil && !errors.Is(err, fs.ErrNotExist) {
			d.log.Warn().Str("path", rel).Err(err).Msg("remove what an earlier download left")
		}
	}
}

// lock waits until no other fetch of rel runs, or ctx ends.
func (d *downloads) lock(ctx context.Context, rel string) (func(), error) {
	d.mu.Lock()
	token, ok := d.locks[rel]
	if !ok {
		token = make(chan struct{}, 1)
		d.locks[rel] = token
	}
	d.mu.Unlock()
	select {
	case token <- struct{}{}:
		return func() { <-token }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("wait for another fetch: %w", context.Cause(ctx))
	}
}

// check tells whether the place of rel holds the file of pin, and removes a file there that
// differs from it.
func (d *downloads) check(ctx context.Context, rel string, pin download.Pin) (bool, error) {
	place := d.place(rel)
	err := verify(ctx, place, pin)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, download.ErrAbsent):
		return false, nil
	case errors.Is(err, download.ErrChecksum):
		d.log.Warn().Str("path", rel).Err(err).Msg("a download differs from its pin: fetching it again")
		if err := os.Remove(place); err != nil {
			return false, fmt.Errorf("remove %s: %w", rel, err)
		}
		return false, nil
	default:
		return false, fmt.Errorf("check %s: %w", rel, err)
	}
}

// fetchFile fetches the file of address into the place of rel, through rel.part.
func (d *downloads) fetchFile(ctx context.Context, rel, address string, pin download.Pin) error {
	place := d.place(rel)
	if err := os.MkdirAll(filepath.Dir(place), 0o700); err != nil {
		return err //nolint:wrapcheck // Fetch says which artifact
	}
	part := place + partSuffix
	resumed, err := d.download(ctx, rel, address, pin, part)
	if resumed && (errors.Is(err, download.ErrChecksum) || errors.Is(err, errNoResume)) {
		// The bytes kept from an earlier download were not a beginning of the pinned file, or the
		// source would not go on from them: once more, from the start.
		d.log.Warn().Str("path", rel).Err(err).Msg("a download did not resume: downloading it from the start")
		_, err = d.download(ctx, rel, address, pin, part)
	}
	if err != nil {
		return err
	}
	return rename(part, place)
}

// download writes the file of address to part, after the bytes part already holds when the source
// allows a resumption, and checks it against pin: a part whose checksum differs is removed.
// resumed tells whether it kept bytes from before.
func (d *downloads) download(ctx context.Context, rel, address string, pin download.Pin, part string) (resumed bool, err error) {
	f, err := os.OpenFile(part, os.O_RDWR|os.O_CREATE, 0o600) //nolint:gosec // a file of the downloads folder
	if err != nil {
		return false, err //nolint:wrapcheck // Fetch says which artifact
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if errors.Is(err, download.ErrChecksum) || errors.Is(err, download.ErrTooLarge) || err != nil && empty(part) {
			// A part that differs from the pin is of no use, nor one with nothing to resume from.
			_ = os.Remove(part)
		}
	}()
	h := sha256.New()
	have, err := hashPrefix(ctx, f, h, pin.Size)
	if err != nil {
		return false, err
	}
	resumed = have > 0
	if have < pin.Size {
		if err := d.receive(ctx, rel, address, pin, f, h, have); err != nil {
			return resumed, err
		}
	}
	if err := f.Sync(); err != nil {
		return resumed, err //nolint:wrapcheck // Fetch says which artifact
	}
	return resumed, matches(h, pin)
}

// empty tells whether file holds no byte.
func empty(file string) bool {
	info, err := os.Stat(file)
	return err == nil && info.Size() == 0
}

// hashPrefix hashes the bytes f holds, up to size, and leaves f at their end: what a download
// resumes after. A file larger than size is emptied.
func hashPrefix(ctx context.Context, f *os.File, h hash.Hash, size int64) (int64, error) {
	info, err := f.Stat()
	if err != nil {
		return 0, err //nolint:wrapcheck // Fetch says which artifact
	}
	have := info.Size()
	if have > size {
		if err := f.Truncate(0); err != nil {
			return 0, err //nolint:wrapcheck // Fetch says which artifact
		}
		have = 0
	}
	if _, err := io.CopyN(h, ctxReader{ctx: ctx, r: f}, have); err != nil {
		return 0, err //nolint:wrapcheck // Fetch says which artifact
	}
	return have, nil
}

// receive appends the bytes of address from have to f and h; a source that does not resume rewrites
// f from its start.
func (d *downloads) receive(ctx context.Context, rel, address string, pin download.Pin, f *os.File, h hash.Hash, have int64) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	resp, err := d.get(ctx, address, have)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusPartialContent:
		if have == 0 || startsAt(resp.Header.Get("Content-Range")) != have {
			_ = restart(f, h)
			return fmt.Errorf("%w: %s answered another range than from byte %d", errNoResume, address, have)
		}
	case http.StatusOK:
		if have > 0 {
			d.log.Info().Str("path", rel).Msg("the source does not resume downloads: downloading from the start")
		}
		if err := restart(f, h); err != nil {
			return err
		}
		have = 0
	case http.StatusRequestedRangeNotSatisfiable:
		_ = restart(f, h)
		return fmt.Errorf("%w: %s refused to resume at byte %d", errNoResume, address, have)
	default:
		return fmt.Errorf("GET %s: %s", address, resp.Status)
	}
	if resp.ContentLength > pin.Size-have {
		return fmt.Errorf("%w: %s gives %d bytes more than its pin of %d", download.ErrTooLarge, address, have+resp.ContentLength-pin.Size, pin.Size)
	}
	progress := &progress{log: d.log, fetches: d.fetches, path: rel, total: pin.Size, done: have}
	progress.start()
	defer d.fetches.End(rel)
	stalled := time.AfterFunc(d.stall, func() { cancel(errStalled) })
	defer stalled.Stop()
	body := &watchdog{r: resp.Body, timer: stalled, stall: d.stall}
	// One byte more than the pin tells a larger file from the pinned one.
	n, err := io.Copy(io.MultiWriter(f, h, progress), io.LimitReader(body, pin.Size-have+1))
	if err != nil {
		if cause := context.Cause(ctx); errors.Is(cause, errStalled) {
			return fmt.Errorf("%s: %w after %d of %d bytes", address, cause, have+n, pin.Size)
		}
		return fmt.Errorf("%s: cut after %d of %d bytes: %w", address, have+n, pin.Size, err)
	}
	switch got := have + n; {
	case got > pin.Size:
		return fmt.Errorf("%w: %s gives more than its pin of %d bytes", download.ErrTooLarge, address, pin.Size)
	case got < pin.Size:
		return fmt.Errorf("%s: cut after %d of %d bytes", address, got, pin.Size)
	}
	progress.end()
	return nil
}

var (
	// errStalled is the cause of a download given up for receiving nothing.
	errStalled = errors.New("no byte received for too long")
	// errNoResume is returned when a source does not go on from the bytes a download kept.
	errNoResume = errors.New("the download could not resume")
)

// get asks address for its bytes from offset on.
func (d *downloads) get(ctx context.Context, address string, offset int64) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err //nolint:wrapcheck // Fetch says which artifact
	}
	if offset > 0 {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(offset, 10)+"-")
	}
	resp, err := d.client.Do(req)
	if err != nil {
		// A source may redirect to an address signed in its query, a credential: the error, which
		// the server logs, keeps the address without it.
		if ue := (*url.Error)(nil); errors.As(err, &ue) {
			ue.URL = withoutQuery(ue.URL)
		}
		return nil, err //nolint:wrapcheck // Fetch says which artifact
	}
	return resp, nil
}

// withoutQuery returns address without its user, its query and its fragment.
func withoutQuery(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return "an address that does not parse"
	}
	u.User, u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = nil, "", false, "", ""
	return u.String()
}

// startsAt reads the first byte of a Content-Range header (bytes 100-199/200); -1 when it holds
// none.
func startsAt(contentRange string) int64 {
	rest, ok := strings.CutPrefix(contentRange, "bytes ")
	if !ok {
		return -1
	}
	first, _, ok := strings.Cut(rest, "-")
	if !ok {
		return -1
	}
	n, err := strconv.ParseInt(first, 10, 64)
	if err != nil {
		return -1
	}
	return n
}

// restart empties f and h, for a download from the start.
func restart(f *os.File, h hash.Hash) error {
	h.Reset()
	if err := f.Truncate(0); err != nil {
		return err //nolint:wrapcheck // Fetch says which artifact
	}
	_, err := f.Seek(0, io.SeekStart)
	return err //nolint:wrapcheck // Fetch says which artifact
}

// fetchEntry fetches the zip of a into the place of a.Path + .zip, extracts its entry into the
// place of a.Path, then removes the zip.
func (d *downloads) fetchEntry(ctx context.Context, a download.Artifact) error {
	rel := a.Path + zipSuffix
	whole, err := d.check(ctx, rel, a.Zip.Pin)
	if err != nil {
		return err
	}
	if !whole {
		if err := d.fetchFile(ctx, rel, a.URL, a.Zip.Pin); err != nil {
			return err
		}
	}
	archive := d.place(rel)
	err = d.extract(ctx, archive, a)
	if ctx.Err() == nil {
		// Done, or the pins of the zip and of its entry disagree: the zip is of no more use.
		_ = os.Remove(archive)
	}
	return err
}

// extract writes the entry of a in archive to the place of a.Path, through a.Path.part.
func (d *downloads) extract(ctx context.Context, archive string, a download.Artifact) (err error) {
	r, err := zip.OpenReader(archive)
	if err != nil {
		return err //nolint:wrapcheck // Fetch says which artifact
	}
	defer func() { _ = r.Close() }()
	var entry *zip.File
	for _, f := range r.File {
		if f.Name == a.Zip.Entry {
			entry = f
			break
		}
	}
	if entry == nil {
		return fmt.Errorf("%w: %s holds no %s", download.ErrNoEntry, a.URL, a.Zip.Entry)
	}
	if entry.UncompressedSize64 != uint64(a.Pin.Size) { //nolint:gosec // a pin is positive
		return fmt.Errorf("%w: %s is %d bytes, not %d", download.ErrChecksum, a.Zip.Entry, entry.UncompressedSize64, a.Pin.Size)
	}
	src, err := entry.Open()
	if err != nil {
		return err //nolint:wrapcheck // Fetch says which artifact
	}
	defer func() { _ = src.Close() }()
	place := d.place(a.Path)
	part := place + partSuffix
	f, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600) //nolint:gosec // a file of the downloads folder
	if err != nil {
		return err //nolint:wrapcheck // Fetch says which artifact
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			_ = os.Remove(part)
		}
	}()
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(ctxReader{ctx: ctx, r: src}, a.Pin.Size+1)); err != nil {
		return err //nolint:wrapcheck // Fetch says which artifact
	}
	if err := matches(h, a.Pin); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err //nolint:wrapcheck // Fetch says which artifact
	}
	return rename(part, place)
}

// verify checks that file is the one of pin: ErrAbsent when there is none, ErrChecksum when it
// differs.
func verify(ctx context.Context, file string, pin download.Pin) error {
	f, err := os.Open(file) //nolint:gosec // a file of the downloads folder
	if errors.Is(err, fs.ErrNotExist) {
		return download.ErrAbsent
	}
	if err != nil {
		return err //nolint:wrapcheck // the caller says which artifact
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return err //nolint:wrapcheck // the caller says which artifact
	}
	if !info.Mode().IsRegular() || info.Size() != pin.Size {
		return fmt.Errorf("%w: %d bytes, not %d", download.ErrChecksum, info.Size(), pin.Size)
	}
	h := sha256.New()
	if _, err := io.Copy(h, ctxReader{ctx: ctx, r: f}); err != nil {
		return err //nolint:wrapcheck // the caller says which artifact
	}
	return matches(h, pin)
}

// matches compares what h hashed with pin.
func matches(h hash.Hash, pin download.Pin) error {
	if got := hex.EncodeToString(h.Sum(nil)); got != pin.SHA256 {
		return fmt.Errorf("%w: sha256 %s, not %s", download.ErrChecksum, got, pin.SHA256)
	}
	return nil
}

// rename moves part into place and syncs their folder, so that a crash after it leaves the file in
// place.
func rename(part, place string) error {
	if err := os.Rename(part, place); err != nil {
		return err //nolint:wrapcheck // Fetch says which artifact
	}
	dir, err := os.Open(filepath.Dir(place))
	if err != nil {
		return err //nolint:wrapcheck // Fetch says which artifact
	}
	defer func() { _ = dir.Close() }()
	return dir.Sync() //nolint:wrapcheck // Fetch says which artifact
}

// ctxReader stops reading once its context ends.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, context.Cause(c.ctx) //nolint:wrapcheck // the cause of the context, as it is
	}
	return c.r.Read(p) //nolint:wrapcheck // the error of the reader, as it is
}

// watchdog pushes back the timer of a stall each time its reader gives bytes.
type watchdog struct {
	r     io.Reader
	timer *time.Timer
	stall time.Duration
}

func (w *watchdog) Read(p []byte) (int, error) {
	n, err := w.r.Read(p)
	if n > 0 {
		w.timer.Reset(w.stall)
	}
	return n, err //nolint:wrapcheck // the error of the body, as it is
}

// progress logs how much of a download is done, at its start, at every tenth, and at its end, and
// tells fetches as it goes.
type progress struct {
	log     zerolog.Logger
	fetches *download.Fetches
	path    string
	total   int64
	done    int64
	// next is the percentage of the next line.
	next int64
}

func (p *progress) start() {
	p.report()
	p.next = p.percent()/10*10 + 10
	p.log.Info().Str("path", p.path).Int64("bytes", p.done).Int64("total", p.total).Int64("percent", p.percent()).Msg("downloading")
}

func (p *progress) Write(b []byte) (int, error) {
	p.done += int64(len(b))
	p.report()
	if pct := p.percent(); pct >= p.next && pct < 100 {
		p.log.Info().Str("path", p.path).Int64("bytes", p.done).Int64("total", p.total).Int64("percent", pct).Msg("downloading")
		p.next = pct/10*10 + 10
	}
	return len(b), nil
}

func (p *progress) end() {
	p.log.Info().Str("path", p.path).Int64("bytes", p.done).Msg("downloaded")
}

// report tells the fetches how far the download stands.
func (p *progress) report() {
	p.fetches.Report(download.Progress{Path: p.path, Done: p.done, Total: p.total})
}

func (p *progress) percent() int64 {
	return p.done * 100 / p.total
}
