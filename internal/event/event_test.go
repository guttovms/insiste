package event

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"testing"
	"time"

	"github.com/guttovms/insiste/internal/provider"
)

func TestBodySurvivesTheQueueByteByByte(t *testing.T) {
	body := []byte("{\"name\": \"São João\",\r\n \"total\": 10.50}\n")
	packed, err := Compress(body)
	if err != nil {
		t.Fatal(err)
	}
	sent := Event{Provider: provider.Stripe, ID: "evt_1", Body: packed}.NewRound(time.Now())

	data, err := json.Marshal(sent)
	if err != nil {
		t.Fatal(err)
	}
	var got Message
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	raw, err := got.RawBody()
	if err != nil || !bytes.Equal(raw, body) {
		t.Fatalf("got %q, %v", raw, err)
	}
	if got.Key() != "stripe/evt_1" || got.Round != sent.Round || !got.StartedAt.Equal(sent.StartedAt) {
		t.Fatalf("got %+v", got)
	}
}

func TestAMessageWithoutATraceStaysTheSame(t *testing.T) {
	data, err := json.Marshal(Event{Provider: provider.Stripe, ID: "evt_1"}.NewRound(time.Now()))
	if err != nil || bytes.Contains(data, []byte(`"trace"`)) {
		t.Fatalf("got %s, %v", data, err)
	}
	var got Message
	if err := json.Unmarshal(data, &got); err != nil || got.Trace != "" || got.Key() != "stripe/evt_1" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestEachRoundHasItsOwnCode(t *testing.T) {
	e := Event{Provider: provider.Stripe, ID: "evt_1"}
	if e.NewRound(time.Now()).Round == e.NewRound(time.Now()).Round {
		t.Fatal("two rounds got the same code")
	}
}

func TestCompressRefusesWhatTheDatabaseCannotStore(t *testing.T) {
	large := make([]byte, MaxCompressed+1)
	rand.Read(large)
	if _, err := Compress(large); err != ErrTooLarge {
		t.Fatalf("got %v, want %v", err, ErrTooLarge)
	}
	if _, err := Compress(bytes.Repeat([]byte("a"), 2<<20)); err != nil {
		t.Fatalf("2 MB that compress well should pass: %v", err)
	}
}
