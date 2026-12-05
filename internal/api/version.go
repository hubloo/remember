package api

import (
	"context"
	"net/http"
	"slices"

	"github.com/hubloo/remember/internal/transport"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
	"github.com/hubloo/remember/pkg/version"
)

// APIVersions are the versions of the API the server serves, which a client checks its own is
// among (docs/conventions/api-evolution.md).
var APIVersions = []string{"v1"}

// versionRoutes are the routes of VersionService.
func versionRoutes() []Route {
	return []Route{Handle(http.MethodGet, "/v1/version", getVersion)}
}

// getVersion answers the version of the server and the versions of the API it serves.
func getVersion(context.Context, transport.Identity, *rememberv1.GetVersionRequest) (*rememberv1.GetVersionResponse, error) {
	build := version.Current()
	return &rememberv1.GetVersionResponse{
		Version: build.Version, Commit: build.Commit, Go: build.Go, ApiVersions: slices.Clone(APIVersions),
	}, nil
}
