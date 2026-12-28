package provider

import (
	"net/http"
	"testing"
	"time"

	"github.com/stripe/stripe-go/v87/webhook"
)

const stripeSecret = "whsec_test"

var stripeBody = []byte(`{"id":"evt_1","object":"event","type":"payment_intent.succeeded"}`)

func officialHeader(at time.Time, body []byte) http.Header {
	signed := webhook.GenerateTestSignedPayload(&webhook.UnsignedPayload{
		Payload: body, Secret: stripeSecret, Timestamp: at,
	})
	return http.Header{"Stripe-Signature": {signed.Header}, "Content-Type": {"application/json"}}
}

func TestStripeVerify(t *testing.T) {
	now := time.Now()
	valid := officialHeader(now, stripeBody).Get("Stripe-Signature")
	cases := []struct {
		name   string
		header string
		body   []byte
		now    time.Time
		want   error
	}{
		{"valid", valid, stripeBody, now, nil},
		{"valid after 4 minutes", valid, stripeBody, now.Add(4 * time.Minute), nil},
		{"expired", valid, stripeBody, now.Add(6 * time.Minute), ErrSignature},
		{"second signature valid, as in a secret change", valid[:12] + ",v1=00" + valid[12:], stripeBody, now, nil},
		{"changed body", valid, []byte(`{"id":"evt_2"}`), now, ErrSignature},
		{"wrong signature", "t=" + valid[2:12] + ",v1=00", stripeBody, now, ErrSignature},
		{"no timestamp", valid[13:], stripeBody, now, ErrSignature},
		{"no header", "", stripeBody, now, ErrSignature},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := NewStripe(stripeSecret).Verify(http.Header{"Stripe-Signature": {c.header}}, c.body, c.now)
			if got != c.want {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestStripeSignsAgainForALateDelivery(t *testing.T) {
	old := officialHeader(time.Now().Add(-5*time.Hour), stripeBody)
	if webhook.ValidatePayload(stripeBody, old.Get("Stripe-Signature"), stripeSecret) == nil {
		t.Fatal("the official library should refuse a signature from 5 hours ago")
	}

	p := NewStripe(stripeSecret)
	out := p.Forward(old)
	p.Sign(out, stripeBody, time.Now())

	if err := webhook.ValidatePayload(stripeBody, out.Get("Stripe-Signature"), stripeSecret); err != nil {
		t.Fatalf("the official library refused the new signature: %v", err)
	}
	if out.Get("Content-Type") != "application/json" {
		t.Fatalf("content type was lost: %v", out)
	}
}

func TestStripeEventID(t *testing.T) {
	p := NewStripe(stripeSecret)
	if id, err := p.EventID(nil, stripeBody); id != "evt_1" || err != nil {
		t.Fatalf("got %q, %v", id, err)
	}
	for _, body := range []string{`{}`, `not json`} {
		if _, err := p.EventID(nil, []byte(body)); err != ErrNoID {
			t.Fatalf("%s: got %v, want %v", body, err, ErrNoID)
		}
	}
}
