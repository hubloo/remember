package doctor

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/jobs"
)

// setAsideCheck tells whether the runner of the work in the background set items aside, each after
// failing jobs.MaxAttempts times: what they were about stays out of the memory. It says how many
// of each work, never their keys.
type setAsideCheck struct {
	home   config.Home
	ledger Ledger
}

// NewSetAsideCheck returns the check of the work the server of home set aside, which ledger reads.
func NewSetAsideCheck(home config.Home, ledger Ledger) Check {
	return setAsideCheck{home: home, ledger: ledger}
}

func (setAsideCheck) Name() string { return "set-aside" }

func (c setAsideCheck) Run(ctx context.Context) Result {
	all, err := c.ledger.SetAside(ctx)
	if err != nil {
		return Fail(fmt.Sprintf("the work set aside cannot be read: %v", err),
			"restart the server, which migrates its database as it starts: `remember install`; its log is "+c.home.ServerLog())
	}
	if len(all) == 0 {
		return OK("no work is set aside")
	}
	counts := map[string]int{}
	codes := map[string][]string{}
	first := all[0].SetAsideAt
	for _, a := range all {
		counts[a.Work]++
		if a.Error != "" && !slices.Contains(codes[a.Work], a.Error) {
			codes[a.Work] = append(codes[a.Work], a.Error)
		}
		if a.SetAsideAt.Before(first) {
			first = a.SetAsideAt
		}
	}
	works := make([]string, 0, len(counts))
	for _, work := range slices.Sorted(maps.Keys(counts)) {
		line := fmt.Sprintf("%d of %s", counts[work], work)
		if len(codes[work]) > 0 {
			slices.Sort(codes[work])
			line += " (" + strings.Join(codes[work], ", ") + ")"
		}
		works = append(works, line)
	}
	return Warn(fmt.Sprintf("%d %s set aside after %d failures each, the first on %s: %s; the memory misses what %s about",
		len(all), plural(len(all), "item is", "items are"), jobs.MaxAttempts, first.Local().Format("2 Jan 15:04"),
		strings.Join(works, ", "), plural(len(all), "it was", "they were")),
		"read "+c.home.ServerLog()+" for why they failed: the server tries them again 30 days after it set them aside")
}
