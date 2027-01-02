package event

import (
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/guttovms/insiste/internal/provider"
)

const MaxCompressed = 350 << 10

var ErrTooLarge = errors.New("event too large")

type Event struct {
	Provider   provider.Name `json:"provider" dynamodbav:"provider"`
	ID         string        `json:"id" dynamodbav:"event_id"`
	Body       []byte        `json:"body" dynamodbav:"body"`
	Headers    http.Header   `json:"headers" dynamodbav:"headers"`
	ReceivedAt time.Time     `json:"received_at" dynamodbav:"received_at"`
}

type Message struct {
	Event
	Round     string    `json:"round"`
	StartedAt time.Time `json:"started_at"`
	Trace     string    `json:"trace,omitempty"`
}

func (e Event) Key() string { return string(e.Provider) + "/" + e.ID }

func (e Event) NewRound(now time.Time) Message {
	return Message{Event: e, Round: rand.Text(), StartedAt: now.UTC()}
}

func (e Event) RawBody() ([]byte, error) {
	r, err := gzip.NewReader(bytes.NewReader(e.Body))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(r)
}

func Compress(body []byte) ([]byte, error) {
	var out bytes.Buffer
	w := gzip.NewWriter(&out)
	if _, err := w.Write(body); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	if out.Len() > MaxCompressed {
		return nil, ErrTooLarge
	}
	return out.Bytes(), nil
}
