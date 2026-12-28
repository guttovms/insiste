package delivery

import (
	"testing"
	"time"

	"github.com/guttovms/insiste/internal/event"
	"github.com/guttovms/insiste/internal/history"
)

var production = Policy{
	Waits:    []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, 30 * time.Minute, time.Hour},
	Deadline: 72 * time.Hour,
}

func TestDecide(t *testing.T) {
	now := time.Now()
	record := func(s history.State) *history.Record {
		return &history.Record{State: s, Round: "current", RoundAt: now, NextAt: now}
	}
	late := func(by time.Duration) *history.Record {
		return &history.Record{State: history.Pending, Round: "current", RoundAt: now.Add(-time.Hour), NextAt: now.Add(-by)}
	}
	cases := []struct {
		name  string
		seen  *history.Record
		round string
		want  Action
	}{
		{"new event", nil, "any", Create},
		{"pending, same round", record(history.Pending), "current", Deliver},
		{"pending, other round", record(history.Pending), "other", Drop},
		{"pending, other round, 10 minutes late", late(10 * time.Minute), "other", Drop},
		{"pending, other round, 20 minutes late", late(20 * time.Minute), "other", Reopen},
		{"pending, same round, 20 minutes late", late(20 * time.Minute), "current", Deliver},
		{"delivered, same round", record(history.Delivered), "current", Drop},
		{"delivered, other round", record(history.Delivered), "other", Reopen},
		{"delivered, older round", record(history.Delivered), "older", Drop},
		{"gave up, older round", record(history.GaveUp), "older", Drop},
		{"pending, older round, 20 minutes late", late(20 * time.Minute), "older", Drop},
		{"gave up, same round", record(history.GaveUp), "current", Drop},
		{"gave up, other round", record(history.GaveUp), "other", Reopen},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := event.Message{Round: c.round, StartedAt: now.Add(time.Second)}
			if c.round == "older" {
				m.StartedAt = now.Add(-2 * time.Hour)
			}
			if got := Decide(c.seen, m, now); got != c.want {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestWaitsUntilItGivesUp(t *testing.T) {
	start := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	now := start
	var minutes []int
	attempts := 0
	for {
		attempts++
		wait, again := production.Next(attempts, start, now, 0.5)
		if !again {
			break
		}
		now = now.Add(wait)
		minutes = append(minutes, int(now.Sub(start).Minutes()))
	}
	for i, want := range []int{1, 6, 21, 51, 111, 171, 231, 291, 351} {
		if minutes[i] != want {
			t.Fatalf("attempt %d at minute %d, want %d", i+2, minutes[i], want)
		}
	}
	if attempts != 77 {
		t.Fatalf("got %d attempts, want 77: 76 within 3 days and the last one", attempts)
	}
}

func TestWaitVariesUpToTenPercent(t *testing.T) {
	now := time.Now()
	shortest, _ := production.Next(9, now, now, 0)
	longest, _ := production.Next(9, now, now, 1)
	if shortest.Round(time.Second) != 54*time.Minute || longest.Round(time.Second) != 66*time.Minute {
		t.Fatalf("got %v and %v", shortest, longest)
	}
}
