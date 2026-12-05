package api

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/hubloo/remember/internal/transport"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
	"github.com/hubloo/remember/pkg/version"
)

// APIVersions are the versions of the API the server serves, which a client checks its own is
// among (docs/conventions/api-evolution.md).
var APIVersions = []string{"v1"}

// versionsHeader names, in every answer of the API, the versions of the API the server serves, so
// that a client checks its own is among them on the answer of its first request rather than asking
// GET /v1/version before it (docs/api.md).
const versionsHeader = "Remember-Api-Versions"

// servedVersions is the value of versionsHeader: APIVersions, separated by commas.
func servedVersions() string {
	return strings.Join(APIVersions, ", ")
}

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
