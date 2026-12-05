package knowledge_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/knowledge"
)

func TestTheVerdictsOfTheMergingParseBack(t *testing.T) {
	for _, v := range []knowledge.Verdict{knowledge.VerdictNew, knowledge.VerdictKnown, knowledge.VerdictReplaces, knowledge.VerdictContradicts} {
		got, err := knowledge.ParseVerdict(string(v))
		require.NoError(t, err)
		assert.Equal(t, v, got)
	}
	for _, s := range []string{"", "New", "unknown"} {
		_, err := knowledge.ParseVerdict(s)
		assert.ErrorIs(t, err, knowledge.ErrInvalidVerdict, s)
	}
}

type dropper struct{}

func (dropper) Drop(context.Context, int64, int64) error { return nil }

func TestAsDropperAddsADropperToItsGroup(t *testing.T) {
	var got []knowledge.Dropper
	app := fxtest.New(t,
		fx.Provide(knowledge.AsDropper(func() dropper { return dropper{} })),
		fx.Invoke(fx.Annotate(func(droppers []knowledge.Dropper) { got = droppers }, fx.ParamTags(knowledge.DroppersGroup))),
	)
	app.RequireStart().RequireStop()
	assert.Len(t, got, 1)
}
