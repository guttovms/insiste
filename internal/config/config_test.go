package config

import (
	"strings"
	"testing"
	"time"
)

func load(allowHTTP bool, pairs ...string) (Config, error) {
	env := map[string]string{}
	for i := 0; i < len(pairs); i += 2 {
		env[pairs[i]] = pairs[i+1]
	}
	return Load(func(key string) string { return env[key] }, allowHTTP)
}

func TestLoadsOneProviderWithTheDefaultWaits(t *testing.T) {
	c, err := load(false, "STRIPE_WEBHOOK_SECRET", "s", "STRIPE_TARGET_URL", "https://shop.example/stripe")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Providers) != 1 || len(c.Targets) != 1 || len(c.Policy.Waits) != 5 ||
		c.Policy.Waits[4] != time.Hour || c.Policy.Deadline != 72*time.Hour {
		t.Fatalf("got %+v", c)
	}
}

func TestRefusesToStart(t *testing.T) {
	stripe := []string{"STRIPE_WEBHOOK_SECRET", "top-secret", "STRIPE_TARGET_URL", "https://shop.example/stripe"}
	cases := []struct {
		name  string
		pairs []string
		want  string
	}{
		{"nothing set", nil, "Stripe, Shopify or both"},
		{"no secret", []string{"SHOPIFY_TARGET_URL", "https://shop.example"}, "SHOPIFY_WEBHOOK_SECRET"},
		{"no target", []string{"STRIPE_WEBHOOK_SECRET", "top-secret"}, "STRIPE_TARGET_URL"},
		{"plain http", []string{"STRIPE_WEBHOOK_SECRET", "top-secret", "STRIPE_TARGET_URL", "http://shop.example"}, "https"},
		{"bad waits", append(stripe, "INSISTE_WAITS", "1m,soon"), "INSISTE_WAITS"},
		{"wait above the queue limit", append(stripe, "INSISTE_WAITS", "11h"), "INSISTE_WAITS"},
		{"deadline above what the queue keeps", append(stripe, "INSISTE_DEADLINE", "360h"), "INSISTE_DEADLINE"},
		{"bad deadline", append(stripe, "INSISTE_DEADLINE", "never"), "INSISTE_DEADLINE"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := load(false, c.pairs...)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want something about %q", err, c.want)
			}
			if strings.Contains(err.Error(), "top-secret") {
				t.Fatal("the error shows the secret")
			}
		})
	}
}

func TestPlainHTTPOnlyWhenAllowed(t *testing.T) {
	if _, err := load(true, "STRIPE_WEBHOOK_SECRET", "s", "STRIPE_TARGET_URL", "http://127.0.0.1:8081/stripe"); err != nil {
		t.Fatal(err)
	}
}

func TestProvidersNeedASecret(t *testing.T) {
	if _, err := Providers(func(string) string { return "" }); err == nil {
		t.Fatal("it started without a secret")
	}
	found, err := Providers(func(key string) string { return map[string]string{"SHOPIFY_WEBHOOK_SECRET": "s"}[key] })
	if err != nil || len(found) != 1 || found["shopify"] == nil {
		t.Fatalf("got %v, %v", found, err)
	}
}
