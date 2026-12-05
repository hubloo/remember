// Package api serves the routes of the server: the RPCs of proto/remember/v1 over HTTP, on the
// listeners of the transports (docs/api.md). A route is a typed handler of its request, which the
// module of a service gives the API. The API reads the request in JSON or binary protobuf within
// the bounds of its route, checks who it comes from, and answers the sentinel errors the domains
// gave it with their stable code, so that it knows no domain.
package api
