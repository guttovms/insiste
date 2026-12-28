package provider

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	stripeSignature = "Stripe-Signature"
	stripeTolerance = 5 * time.Minute
)

type stripe struct{ secret string }

func NewStripe(secret string) Provider { return stripe{secret} }

func (p stripe) Verify(h http.Header, body []byte, now time.Time) error {
	var stamp string
	var signatures []string
	for part := range strings.SplitSeq(h.Get(stripeSignature), ",") {
		key, value, _ := strings.Cut(strings.TrimSpace(part), "=")
		switch key {
		case "t":
			stamp = value
		case "v1":
			signatures = append(signatures, value)
		}
	}
	seconds, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil || now.Sub(time.Unix(seconds, 0)) > stripeTolerance {
		return ErrSignature
	}
	want := []byte(p.signature(stamp, body))
	for _, got := range signatures {
		if hmac.Equal([]byte(got), want) {
			return nil
		}
	}
	return ErrSignature
}

func (p stripe) EventID(_ http.Header, body []byte) (string, error) {
	var payload struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &payload); err != nil || payload.ID == "" {
		return "", ErrNoID
	}
	return payload.ID, nil
}

func (p stripe) Forward(h http.Header) http.Header {
	return http.Header{"Content-Type": h.Values("Content-Type")}
}

func (p stripe) Sign(h http.Header, body []byte, now time.Time) {
	stamp := strconv.FormatInt(now.Unix(), 10)
	h.Set(stripeSignature, "t="+stamp+",v1="+p.signature(stamp, body))
}

func (p stripe) signature(stamp string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(p.secret))
	mac.Write([]byte(stamp + "."))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}
