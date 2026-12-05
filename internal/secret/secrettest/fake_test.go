package secrettest_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/secret"
	"github.com/hubloo/remember/internal/secret/secrettest"
)

func TestFakePassesTheContract(t *testing.T) {
	secrettest.Run(t, func(*testing.T) secret.Keys { return secrettest.NewFake(nil) })
}

func TestFakeHoldsTheKeysItIsGiven(t *testing.T) {
	given := map[string]string{"claude": "sk-example"}
	fake := secrettest.NewFake(given)
	given["claude"] = "sk-changed"

	key, ok, err := fake.Key(t.Context(), "claude")

	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, "sk-example", key)
}

func TestFakeRefusesASeedSetWouldRefuse(t *testing.T) {
	for name, seed := range map[string]map[string]string{
		"a name of no provider": {"Claude": "sk-example"},
		"an empty key":          {"claude": ""},
		"no key":                {"claude": "sk example"},
	} {
		assert.Panics(t, func() { secrettest.NewFake(seed) }, name)
	}
}
