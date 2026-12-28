package provider

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"strings"
	"time"
)

const (
	shopifySignature = "X-Shopify-Hmac-Sha256"
	shopifyID        = "X-Shopify-Webhook-Id"
)

type shopify struct{ secret string }

func NewShopify(secret string) Provider { return shopify{secret} }

func SignShopify(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func (p shopify) Verify(h http.Header, body []byte, _ time.Time) error {
	if !hmac.Equal([]byte(h.Get(shopifySignature)), []byte(SignShopify(p.secret, body))) {
		return ErrSignature
	}
	return nil
}

func (p shopify) EventID(h http.Header, _ []byte) (string, error) {
	if id := h.Get(shopifyID); id != "" {
		return id, nil
	}
	return "", ErrNoID
}

func (p shopify) Forward(h http.Header) http.Header {
	kept := http.Header{"Content-Type": h.Values("Content-Type")}
	for name, values := range h {
		if strings.HasPrefix(name, "X-Shopify-") {
			kept[name] = values
		}
	}
	return kept
}

func (p shopify) Sign(http.Header, []byte, time.Time) {}
