package dns_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/credential"
	"github.com/hubloo/remember/internal/credential/credentialtest"
	"github.com/hubloo/remember/internal/credential/dns"
)

func TestContract(t *testing.T) {
	credentialtest.RunResolver(t, func(*testing.T) credential.Resolver { return dns.NewResolver() })
}

func TestModuleProvidesTheResolverOfTheSystem(t *testing.T) {
	var r credential.Resolver
	app := fxtest.New(t, dns.Module, fx.Populate(&r))
	app.RequireStart().RequireStop()

	assert.NotNil(t, r)
}
