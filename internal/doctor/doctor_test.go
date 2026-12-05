package doctor_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/hubloo/remember/internal/doctor"
)

func TestStatusReadsAsItsWord(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "ok", doctor.StatusOK.String())
	assert.Equal(t, "warn", doctor.StatusWarn.String())
	assert.Equal(t, "fail", doctor.StatusFail.String())
	assert.Equal(t, "unknown", doctor.Status(7).String())
}

func TestResultsKeepTheirFindingAndTheirFix(t *testing.T) {
	t.Parallel()

	assert.Equal(t, doctor.Result{Status: doctor.StatusOK, Finding: "fine"}, doctor.OK("fine"))
	assert.Equal(t, doctor.Result{Status: doctor.StatusWarn, Finding: "late", Fix: "wait"}, doctor.Warn("late", "wait"))
	assert.Equal(t, doctor.Result{Status: doctor.StatusFail, Finding: "gone", Fix: "start"}, doctor.Fail("gone", "start"))
}
