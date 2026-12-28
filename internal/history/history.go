package history

import (
	"errors"
	"time"
)

const grace = 15 * time.Minute

type State string

const (
	Pending   State = "pending"
	Delivered State = "delivered"
	GaveUp    State = "gave_up"
)

var (
	ErrChanged  = errors.New("event changed by another message")
	ErrNotFound = errors.New("event not found")
)

type Record struct {
	Key        string    `dynamodbav:"pk"`
	State      State     `dynamodbav:"state"`
	Round      string    `dynamodbav:"round"`
	RoundAt    time.Time `dynamodbav:"round_at"`
	Attempts   int       `dynamodbav:"attempts"`
	ReceivedAt time.Time `dynamodbav:"received_at"`
	UpdatedAt  time.Time `dynamodbav:"updated_at"`
	NextAt     time.Time `dynamodbav:"next_at"`
	ExpiresAt  int64     `dynamodbav:"expires_at"`
}

// Abandoned reports whether the next attempt is so late that its message must be gone.
func (r Record) Abandoned(now time.Time) bool {
	return r.State == Pending && now.Sub(r.NextAt) > grace
}

type Attempt struct {
	Round   string        `dynamodbav:"round"`
	Number  int           `dynamodbav:"number"`
	At      time.Time     `dynamodbav:"at"`
	Status  int           `dynamodbav:"status"`
	Failure string        `dynamodbav:"failure"`
	Took    time.Duration `dynamodbav:"took"`
}
