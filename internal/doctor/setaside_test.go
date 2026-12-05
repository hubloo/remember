package doctor_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"github.com/hubloo/remember/internal/doctor"
	"github.com/hubloo/remember/internal/doctor/mocks"
	"github.com/hubloo/remember/internal/jobs"
)

// ledgerOf is a ledger whose items set aside are all, or err.
func ledgerOf(t *testing.T, all []jobs.Attempts, err error) *mocks.Ledger {
	t.Helper()
	l := mocks.NewLedger(t)
	l.EXPECT().SetAside(mock.Anything).Return(all, err)
	return l
}

func TestSetAsideCheckPassesWhenNothingIsSetAside(t *testing.T) {
	t.Parallel()
	check := doctor.NewSetAsideCheck(newHome(t), ledgerOf(t, nil, nil))

	result := check.Run(t.Context())

	assert.Equal(t, "set-aside", check.Name())
	assert.Equal(t, doctor.OK("no work is set aside"), result)
}

func TestSetAsideCheckCountsTheItemsOfEachWork(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	first := time.Date(2026, 12, 4, 21, 36, 0, 0, time.Local)
	all := []jobs.Attempts{
		{Work: "session.end", Key: "secret-key-1", Count: 5, Error: "JOB_DEADLINE", SetAsideAt: first.Add(time.Hour)},
		{Work: "journal.write", Key: "secret-key-2", Count: 5, Error: "MODEL_UNAVAILABLE", SetAsideAt: first},
		{Work: "journal.write", Key: "secret-key-3", Count: 5, Error: "JOB_PANICKED", SetAsideAt: first.Add(2 * time.Hour)},
		{Work: "journal.write", Key: "secret-key-4", Count: 5, Error: "MODEL_UNAVAILABLE", SetAsideAt: first.Add(3 * time.Hour)},
		{Work: "facts.merge", Key: "secret-key-5", Count: 5, SetAsideAt: first.Add(4 * time.Hour)},
	}

	result := doctor.NewSetAsideCheck(home, ledgerOf(t, all, nil)).Run(t.Context())

	assert.Equal(t, doctor.Warn("5 items are set aside after 5 failures each, the first on 4 Dec 21:36: "+
		"1 of facts.merge, 3 of journal.write (JOB_PANICKED, MODEL_UNAVAILABLE), 1 of session.end (JOB_DEADLINE); "+
		"the memory misses what they were about",
		"read "+home.ServerLog()+" for why they failed: the server tries them again 30 days after it set them aside"), result)
	assert.NotContains(t, result.Finding, "secret-key")
}

func TestSetAsideCheckSaysOneItem(t *testing.T) {
	t.Parallel()
	all := []jobs.Attempts{{Work: "journal.write", Key: "k", Count: 5, Error: "MODEL_UNAVAILABLE", SetAsideAt: time.Now()}}

	result := doctor.NewSetAsideCheck(newHome(t), ledgerOf(t, all, nil)).Run(t.Context())

	assert.Equal(t, doctor.StatusWarn, result.Status)
	assert.Contains(t, result.Finding, "1 item is set aside")
	assert.Contains(t, result.Finding, "what it was about")
}

func TestSetAsideCheckFailsALedgerItCannotRead(t *testing.T) {
	t.Parallel()
	home := newHome(t)

	result := doctor.NewSetAsideCheck(home, ledgerOf(t, nil, errors.New("no such table: job_attempts"))).Run(t.Context())

	assert.Equal(t, doctor.Fail("the work set aside cannot be read: no such table: job_attempts",
		"restart the server, which migrates its database as it starts: `remember install`; its log is "+home.ServerLog()), result)
}
