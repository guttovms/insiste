package integration

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/guttovms/insiste/internal/cli"
	"github.com/guttovms/insiste/internal/fake"
	"github.com/guttovms/insiste/internal/history"
	"github.com/guttovms/insiste/internal/provider"
)

func TestGivesUpAndCanBeSentAgain(t *testing.T) {
	t.Parallel()
	s := newSystem(t)
	s.handler.Policy.Deadline = 2 * time.Second
	s.turn("/off")
	s.work(t)
	s.send(t, provider.Stripe, "evt_1")
	s.waitFor(t, "stripe/evt_1", history.Pending, 1)

	var out bytes.Buffer
	command := cli.CLI{History: s.history, Queue: s.queue, Now: time.Now, Out: &out}
	if err := command.Run(t.Context(), []string{"resend", "stripe/evt_1"}); err == nil {
		t.Fatal("a pending event should not be sent again")
	}
	s.waitFor(t, "stripe/evt_1", history.GaveUp, 2)
	if err := command.Run(t.Context(), []string{"list"}); err != nil || !strings.Contains(out.String(), "gave_up") {
		t.Fatalf("got %q, %v", out.String(), err)
	}

	s.turn("/on")
	if err := command.Run(t.Context(), []string{"resend", "stripe/evt_1"}); err != nil {
		t.Fatal(err)
	}
	s.waitFor(t, "stripe/evt_1", history.Delivered, 1)

	out.Reset()
	if err := command.Run(t.Context(), []string{"show", "stripe/evt_1"}); err != nil {
		t.Fatal(err)
	}
	if text := out.String(); !strings.Contains(text, "503") || !strings.Contains(text, "200") || strings.Contains(text, fake.Customer) {
		t.Fatalf("got %s", text)
	}
	if err := command.Run(t.Context(), []string{"show", "stripe/unknown"}); !errors.Is(err, history.ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestANoticeWhoseMessageVanishedCanStartAgain(t *testing.T) {
	t.Parallel()
	s := newSystem(t)
	s.turn("/off")
	s.send(t, provider.Stripe, "evt_1")
	handleOne := func() bool {
		batch, err := s.queue.Receive(t.Context(), time.Second)
		if err != nil || len(batch) != 1 {
			t.Fatalf("got %d messages, %v", len(batch), err)
		}
		done, err := s.handler.Handle(t.Context(), batch[0].Message, batch[0].Receipt)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.queue.Delete(t.Context(), batch[0].Receipt); err != nil {
			t.Fatal(err)
		}
		return done
	}
	if handleOne() {
		t.Fatal("the shop is closed, so the notice should still be pending")
	}

	s.turn("/on")
	later := func() time.Time { return time.Now().Add(20 * time.Minute) }
	command := cli.CLI{History: s.history, Queue: s.queue, Now: time.Now, Out: io.Discard}
	if err := command.Run(t.Context(), []string{"resend", "stripe/evt_1"}); err == nil {
		t.Fatal("the next attempt is not late yet")
	}
	command.Now, s.handler.Now = later, later
	if err := command.Run(t.Context(), []string{"resend", "stripe/evt_1"}); err != nil {
		t.Fatal(err)
	}
	if !handleOne() || s.shop.Accepted()["stripe/evt_1"] != 1 {
		t.Fatalf("got %v", s.shop.Accepted())
	}
}
