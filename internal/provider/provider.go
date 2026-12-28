package provider

import (
	"errors"
	"net/http"
	"time"
)

type Name string

const (
	Stripe  Name = "stripe"
	Shopify Name = "shopify"
)

var (
	ErrSignature = errors.New("invalid signature")
	ErrNoID      = errors.New("missing event id")
)

type Provider interface {
	Verify(h http.Header, body []byte, now time.Time) error
	EventID(h http.Header, body []byte) (string, error)
	Forward(h http.Header) http.Header
	Sign(h http.Header, body []byte, now time.Time)
}
