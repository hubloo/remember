package client

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/hubloo/remember/internal/transport"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// maxAnswer bounds what is read of an answer, in bytes: the largest the API gives, the records of
// one get, are far below.
const maxAnswer = 32 << 20

// idleTimeout closes a connection left idle that long, before the server closes it on its side: a
// request sent on a connection the server just closed may fail for nothing.
const idleTimeout = time.Minute

// code is the form of the code of an Error: anything else from the server is left out.
var code = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

// route is a route of the API: its method and its pattern, which names it in the errors, never
// its path, which may hold the identifier of a session.
type route struct {
	method  string
	pattern string
}

func (r route) String() string {
	return r.method + " " + r.pattern
}

// client calls the routes of a server through the connections its transport opens.
type client struct {
	// base is the root URL of the server, without a final slash.
	base  string
	http  *http.Client
	codec codec
	// turn holds one token: the call that takes it reads the version of the server while the
	// others wait.
	turn    chan struct{}
	checked atomic.Bool
}

// newClient returns the client of the server at base, reached through rt.
func newClient(base string, rt *http.Transport, o options) *client {
	rt.IdleConnTimeout = idleTimeout
	c := &client{
		base: strings.TrimSuffix(base, "/"),
		http: &http.Client{
			Transport: rt,
			// The API never redirects: an answer that does is not followed, so that a request never
			// goes anywhere else.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		codec: o.codec,
		turn:  make(chan struct{}, 1),
	}
	c.turn <- struct{}{}
	c.checked.Store(o.checked)
	return c
}

// call sends in to the route r at path with query, and reads the answer into out, once the version
// of the server is checked.
func (c *client) call(ctx context.Context, r route, path string, query url.Values, in, out proto.Message) error {
	if err := c.check(ctx); err != nil {
		return err
	}
	return c.send(ctx, r, path, query, in, out)
}

// check reads the version of the server before the first call of the client, and refuses a server
// that does not serve APIVersion. The next call checks again after a check that failed.
func (c *client) check(ctx context.Context) error {
	if c.checked.Load() {
		return nil
	}
	select {
	case <-c.turn:
	case <-ctx.Done():
		return fmt.Errorf("%s: %w: wait for the version of the server: %w", versionRoute, ErrUnreachable, ctx.Err())
	}
	defer func() { c.turn <- struct{}{} }()
	if c.checked.Load() {
		return nil
	}
	version := &rememberv1.GetVersionResponse{}
	if err := c.send(ctx, versionRoute, versionRoute.pattern, nil, nil, version); err != nil {
		return err
	}
	if !slices.Contains(version.GetApiVersions(), APIVersion) {
		return fmt.Errorf("%w: the server, remember %s, serves the api %s, and this remember speaks %s: update the older one",
			ErrIncompatibleAPI, clip(version.GetVersion()), cmp.Or(clip(strings.Join(version.GetApiVersions(), ", ")), "none"), APIVersion)
	}
	c.checked.Store(true)
	return nil
}

// send sends in to the route r at path with query, and reads the answer into out.
func (c *client) send(ctx context.Context, r route, path string, query url.Values, in, out proto.Message) error {
	var wrote atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err == nil {
				wrote.Store(true)
			}
		},
	})
	req, err := c.request(ctx, r, path, query, in)
	if err != nil {
		return fmt.Errorf("%s: %w", r, err)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%s: %w", r, failure(err, wrote.Load()))
	}
	defer func() { _ = resp.Body.Close() }()
	if err := c.read(resp, out); err != nil {
		return fmt.Errorf("%s: %w", r, err)
	}
	return nil
}

// request returns the request of in to the route r at path with query: in the body of a POST, in
// the codec of the client, which the answer is asked in as well.
func (c *client) request(ctx context.Context, r route, path string, query url.Values, in proto.Message) (*http.Request, error) {
	target := c.base + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	var body io.Reader = http.NoBody
	if r.method == http.MethodPost {
		data, err := c.codec.marshal(in)
		if err != nil {
			return nil, fmt.Errorf("encode the request: %w", err)
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, r.method, target, body)
	if err != nil {
		return nil, fmt.Errorf("make the request: %w", err)
	}
	if body != http.NoBody {
		req.Header.Set("Content-Type", c.codec.mediaType)
	}
	req.Header.Set("Accept", c.codec.mediaType)
	return req, nil
}

// read reads the answer resp into out, or the Error it carries.
func (c *client) read(resp *http.Response, out proto.Message) error {
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return fmt.Errorf("read the answer: %w", err)
	}
	if len(data) > maxAnswer {
		return fmt.Errorf("%w: an answer over %d bytes", ErrUnexpectedAnswer, maxAnswer)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return errorOf(resp, data)
	}
	return codecOf(resp.Header.Get("Content-Type"), c.codec).decode(data, out)
}

// errorOf returns the Error of an answer that is not a success: the code and the sentence it
// carries in a media type of the API, or the code of its status alone, as for the refusal of a
// transport, which carries none.
func errorOf(resp *http.Response, data []byte) *Error {
	envelope := &rememberv1.Error{}
	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || (mediaType != jsonType && mediaType != protobufType) || codecOf(mediaType, jsonCodec).decode(data, envelope) != nil {
		return newError(resp.StatusCode, "", "")
	}
	if !code.MatchString(envelope.GetCode()) {
		return newError(resp.StatusCode, "", envelope.GetMessage())
	}
	return newError(resp.StatusCode, envelope.GetCode(), envelope.GetMessage())
}

// machineError is a failure of this machine before anything left it, such as a key it cannot read:
// the server is not to blame.
type machineError struct{ err error }

func (e *machineError) Error() string { return e.err.Error() }
func (e *machineError) Unwrap() error { return e.err }

// handshakeError is a TLS handshake that failed before any request left the machine.
type handshakeError struct{ err error }

func (e *handshakeError) Error() string { return "tls handshake: " + e.err.Error() }
func (e *handshakeError) Unwrap() error { return e.err }

// failure is the error of a request that got no answer, wrote telling whether it left the machine
// whole: ErrUnreachable when nothing reached the server. The URL of the request is left out.
func failure(err error, wrote bool) error {
	if urlErr, ok := errors.AsType[*url.Error](err); ok {
		err = urlErr.Err
	}
	machine, isMachine := errors.AsType[*machineError](err)
	_, isHandshake := errors.AsType[*handshakeError](err)
	switch {
	case isMachine:
		return machine.err
	case errors.Is(err, transport.ErrUnpinnedServer):
		return fmt.Errorf("the server does not hold the key this machine pinned when it joined: %w", transport.ErrUnpinnedServer)
	case isHandshake:
		return fmt.Errorf("%w: %w", ErrUnreachable, err)
	case refused(err):
		// The server closes the handshake of a key it does not know once it read it, which the
		// machine learns at its first read, whether its request left or not.
		return fmt.Errorf("%w: the server refused the key of this machine", ErrUnauthenticated)
	case !wrote:
		return fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	return fmt.Errorf("no answer: %w", err)
}

// refused tells whether err is an alert the server sent after the handshake.
func refused(err error) bool {
	opErr, ok := errors.AsType[*net.OpError](err)
	return ok && opErr.Op == "remote error"
}
