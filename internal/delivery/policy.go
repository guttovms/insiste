package delivery

import (
	"time"

	"github.com/guttovms/insiste/internal/history"
)

type Policy struct {
	Waits    []time.Duration
	Deadline time.Duration
}

func (p Policy) Next(attempt int, startedAt, now time.Time, random float64) (time.Duration, bool) {
	if now.Sub(startedAt) >= p.Deadline {
		return 0, false
	}
	wait := p.Waits[min(attempt, len(p.Waits))-1]
	return time.Duration(float64(wait) * (0.9 + 0.2*random)), true
}

type Action int

const (
	Drop Action = iota
	Create
	Reopen
	Deliver
)

func Decide(seen *history.Record, round string, now time.Time) Action {
	switch {
	case seen == nil:
		return Create
	case seen.State == history.Pending && seen.Round == round:
		return Deliver
	case seen.Round == round, seen.State == history.Pending && !seen.Abandoned(now):
		return Drop
	default:
		return Reopen
	}
}
