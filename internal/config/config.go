package config

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/guttovms/insiste/internal/delivery"
	"github.com/guttovms/insiste/internal/provider"
)

// SQS keeps a message for 14 days at most, and the last wait can take 11 hours.
const maxDeadline = 13 * 24 * time.Hour

type Config struct {
	Providers map[provider.Name]provider.Provider
	Targets   map[provider.Name]delivery.Target
	Policy    delivery.Policy
}

func Providers(getenv func(string) string) (map[provider.Name]provider.Provider, error) {
	found := map[provider.Name]provider.Provider{}
	if secret := getenv("STRIPE_WEBHOOK_SECRET"); secret != "" {
		found[provider.Stripe] = provider.NewStripe(secret)
	}
	if secret := getenv("SHOPIFY_WEBHOOK_SECRET"); secret != "" {
		found[provider.Shopify] = provider.NewShopify(secret)
	}
	if len(found) == 0 {
		return nil, errors.New("set the secret of Stripe, Shopify or both")
	}
	return found, nil
}

func Load(getenv func(string) string, allowHTTP bool) (Config, error) {
	c := Config{
		Providers: map[provider.Name]provider.Provider{},
		Targets:   map[provider.Name]delivery.Target{},
	}
	var problems []error
	add := func(name provider.Name, prefix string, build func(string) provider.Provider) {
		secret, target := getenv(prefix+"_WEBHOOK_SECRET"), getenv(prefix+"_TARGET_URL")
		if secret == "" && target == "" {
			return
		}
		if secret == "" || target == "" {
			problems = append(problems, fmt.Errorf("%s_WEBHOOK_SECRET and %s_TARGET_URL must be set together", prefix, prefix))
			return
		}
		u, err := url.Parse(target)
		if err != nil || u.Host == "" || !(u.Scheme == "https" || allowHTTP && u.Scheme == "http") {
			problems = append(problems, fmt.Errorf("%s_TARGET_URL must be an https address", prefix))
			return
		}
		c.Providers[name] = build(secret)
		c.Targets[name] = delivery.Target{Provider: c.Providers[name], URL: target}
	}
	add(provider.Stripe, "STRIPE", provider.NewStripe)
	add(provider.Shopify, "SHOPIFY", provider.NewShopify)
	if len(c.Providers) == 0 && len(problems) == 0 {
		problems = append(problems, errors.New("set the secret and the target of Stripe, Shopify or both"))
	}

	waits := getenv("INSISTE_WAITS")
	if waits == "" {
		waits = "1m,5m,15m,30m,1h"
	}
	for part := range strings.SplitSeq(waits, ",") {
		wait, err := time.ParseDuration(strings.TrimSpace(part))
		if err != nil || wait < time.Second || wait > 10*time.Hour {
			problems = append(problems, errors.New("INSISTE_WAITS must be a list of times from 1s to 10h, like 1m,5m,1h"))
			break
		}
		c.Policy.Waits = append(c.Policy.Waits, wait)
	}
	deadline := getenv("INSISTE_DEADLINE")
	if deadline == "" {
		deadline = "72h"
	}
	var err error
	if c.Policy.Deadline, err = time.ParseDuration(deadline); err != nil || c.Policy.Deadline <= 0 || c.Policy.Deadline > maxDeadline {
		problems = append(problems, errors.New("INSISTE_DEADLINE must be a time up to 312h, like 72h"))
	}
	return c, errors.Join(problems...)
}
