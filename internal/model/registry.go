package model

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/hubloo/remember/internal/config"
	kitconfig "github.com/hubloo/remember/pkg/kit/config"
)

var (
	// ErrInvalidConfig is a configuration of the models the server cannot run: a role without a
	// provider or a model, a provider the configuration does not declare, settings the type of the
	// provider does not take.
	ErrInvalidConfig = errors.New("MODEL_INVALID_CONFIG")
	// ErrUnknownType is a provider whose type no implementation registered.
	ErrUnknownType = errors.New("MODEL_UNKNOWN_TYPE")
	// ErrUnknownRole is a role Remember does not have.
	ErrUnknownRole = errors.New("MODEL_UNKNOWN_ROLE")
)

// Spec is a model for a Factory to make: the provider that runs it, and its name there.
type Spec struct {
	// Provider is the name of the provider in the configuration, under which its key is kept.
	Provider string
	// Settings are the settings of the provider as the configuration writes them, for the factory
	// to decode: it refuses a key its type does not take.
	Settings kitconfig.Settings
	// Model is the name the provider knows the model by: an alias or a full name.
	Model string
	// Effort is the effort of a request that names none: the default of the role of the model.
	Effort Effort
}

// Factory makes the models of one type of provider. Each implementation registers its own (see
// AsFactory).
type Factory interface {
	// Type is the type of provider the factory makes models for, as the configuration names it.
	Type() string
	// New returns the model of spec, or ErrInvalidConfig when the type cannot run it. The model
	// gives a request that names no effort the effort of spec.
	New(spec Spec) (Model, error)
}

// Registry gives the model of each role.
type Registry interface {
	// Model returns the model of role, or ErrUnknownRole.
	Model(role Role) (Model, error)
}

type registry struct {
	models map[Role]Model
}

// NewRegistry makes the model of every role of models, with the factory of the type of its
// provider among providers. A configuration that leaves a role without a model, or names a type no
// factory registered, is refused, so that the server never starts with a role it cannot run. The
// providers no role names, such as the one of the embedder, are not read.
func NewRegistry(providers config.Providers, models config.Models, factories []Factory) (Registry, error) {
	byType := make(map[string]Factory, len(factories))
	for _, f := range factories {
		if _, twice := byType[f.Type()]; twice {
			return nil, fmt.Errorf("register the model factories: the type %q is registered twice", f.Type())
		}
		byType[f.Type()] = f
	}
	roles := map[Role]config.Role{Fast: models.Fast, Strong: models.Strong}
	made := make(map[Role]Model, len(roles))
	for _, role := range Roles() {
		m, err := newModel(role, roles[role], providers, byType)
		if err != nil {
			return nil, err
		}
		made[role] = m
	}
	return &registry{models: made}, nil
}

func newModel(role Role, choice config.Role, providers config.Providers, byType map[string]Factory) (Model, error) {
	if choice.Provider == "" {
		return nil, fmt.Errorf("%w: the role %q names no provider", ErrInvalidConfig, role)
	}
	if choice.Model == "" {
		return nil, fmt.Errorf("%w: the role %q names no model", ErrInvalidConfig, role)
	}
	provider, ok := providers[choice.Provider]
	if !ok {
		return nil, fmt.Errorf("%w: the role %q names the provider %q, which the configuration does not declare",
			ErrInvalidConfig, role, choice.Provider)
	}
	factory, ok := byType[provider.Type]
	if !ok {
		return nil, fmt.Errorf("%w: the provider %q has the type %q; the known types are %s",
			ErrUnknownType, choice.Provider, provider.Type, typeList(byType))
	}
	m, err := factory.New(Spec{
		Provider: choice.Provider, Settings: provider.Settings, Model: choice.Model, Effort: DefaultEffort(role),
	})
	if err != nil {
		return nil, fmt.Errorf("make the model of the role %q: %w", role, err)
	}
	return m, nil
}

func (r *registry) Model(role Role) (Model, error) {
	m, ok := r.models[role]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownRole, role)
	}
	return m, nil
}

// typeList names the known types in order, so that the error reads the same at every start.
func typeList(byType map[string]Factory) string {
	if len(byType) == 0 {
		return "none"
	}
	return strings.Join(slices.Sorted(maps.Keys(byType)), ", ")
}
