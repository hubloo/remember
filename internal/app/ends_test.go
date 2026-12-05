package app_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/app"
	jobsmocks "github.com/hubloo/remember/internal/jobs/mocks"
	"github.com/hubloo/remember/internal/journal"
	journalmocks "github.com/hubloo/remember/internal/journal/mocks"
	sessiondomain "github.com/hubloo/remember/internal/session"
)

func TestTheEndsOfTheSessionsFollowTheEntriesOfTheJournal(t *testing.T) {
	writer := journalmocks.NewWriter(t)
	writer.EXPECT().Write(t.Context(), int64(1), int64(7)).Return(nil).Once()
	waker := jobsmocks.NewWaker(t)
	waker.EXPECT().Wake(sessiondomain.WorkName).Once()

	require.NoError(t, app.WakeEnds(writer, waker).Write(t.Context(), 1, 7))
}

func TestAnEntryNotWrittenWakesNoEnd(t *testing.T) {
	failed := errors.New("the model failed")
	writer := journalmocks.NewWriter(t)
	writer.EXPECT().Write(t.Context(), int64(1), int64(7)).Return(failed).Once()

	err := app.WakeEnds(writer, jobsmocks.NewWaker(t)).Write(t.Context(), 1, 7)

	assert.ErrorIs(t, err, failed)
}

func TestTheServerWritesTheJournalWakingTheEnds(t *testing.T) {
	home(t)
	var writer journal.Writer
	started(t, serverConfig(t), fx.Populate(&writer))

	assert.Equal(t, "app.endWaker", fmt.Sprintf("%T", writer))
}
