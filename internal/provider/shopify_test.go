package provider

import (
	"net/http"
	"testing"
	"time"
)

const (
	shopifySecret = "shopify_test"
	shopifyBody   = `{"id":1}`
	// printf '{"id":1}' | openssl dgst -sha256 -hmac shopify_test -binary | base64
	shopifyHmac = "vjzbsX5//qlYX8H5BPIlOgHp4U+Kn4vcYXpbxdotLZQ="
)

func shopifyHeader() http.Header {
	return http.Header{
		"Content-Type":          {"application/json"},
		"User-Agent":            {"Shopify-Captain-Hook"},
		"X-Shopify-Hmac-Sha256": {shopifyHmac},
		"X-Shopify-Topic":       {"orders/create"},
		"X-Shopify-Webhook-Id":  {"delivery-1"},
		"X-Shopify-Event-Id":    {"action-1"},
	}
}

func TestShopifyVerify(t *testing.T) {
	p := NewShopify(shopifySecret)
	if err := p.Verify(shopifyHeader(), []byte(shopifyBody), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := p.Verify(shopifyHeader(), []byte(`{"id":2}`), time.Now()); err != ErrSignature {
		t.Fatalf("changed body: got %v", err)
	}
	if err := p.Verify(http.Header{}, []byte(shopifyBody), time.Now()); err != ErrSignature {
		t.Fatalf("no header: got %v", err)
	}
}

func TestShopifyKeepsTheOriginalSignature(t *testing.T) {
	p := NewShopify(shopifySecret)
	out := p.Forward(shopifyHeader())
	p.Sign(out, []byte(shopifyBody), time.Now().Add(5*time.Hour))

	if out.Get("X-Shopify-Hmac-Sha256") != shopifyHmac || out.Get("X-Shopify-Topic") != "orders/create" {
		t.Fatalf("a Shopify header was lost: %v", out)
	}
	if out.Get("User-Agent") != "" {
		t.Fatal("only the content type and the Shopify headers should be kept")
	}
}

func TestShopifyEventIDIsTheDeliveryID(t *testing.T) {
	p := NewShopify(shopifySecret)
	if id, err := p.EventID(shopifyHeader(), nil); id != "delivery-1" || err != nil {
		t.Fatalf("got %q, %v", id, err)
	}
	if _, err := p.EventID(http.Header{}, nil); err != ErrNoID {
		t.Fatalf("got %v, want %v", err, ErrNoID)
	}
}
