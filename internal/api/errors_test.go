package api_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/hubloo/remember/internal/api"
)

func TestTheStatusOfEachCodeIsThatOfTheTableOfTheAPI(t *testing.T) {
	for code, status := range map[api.Code]int{
		api.InvalidArgument:  http.StatusBadRequest,
		api.Unauthenticated:  http.StatusUnauthorized,
		api.PairingRefused:   http.StatusUnauthorized,
		api.NotFound:         http.StatusNotFound,
		api.MethodNotAllowed: http.StatusMethodNotAllowed,
		api.NetworkOff:       http.StatusConflict,
		api.PublicURLMissing: http.StatusConflict,
		api.PayloadTooLarge:  http.StatusRequestEntityTooLarge,
		api.RateLimited:      http.StatusTooManyRequests,
		api.Internal:         http.StatusInternalServerError,
		api.Unavailable:      http.StatusServiceUnavailable,
		api.Code("TEAPOT"):   http.StatusInternalServerError,
	} {
		assert.Equal(t, status, code.Status(), code)
	}
}
