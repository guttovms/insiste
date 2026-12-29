package main

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/guttovms/insiste/internal/fake"
	"github.com/guttovms/insiste/internal/local"
	"github.com/guttovms/insiste/internal/provider"
)

func main() {
	count := flag.Int("n", 10, "how many fake notices to send")
	to := flag.String("to", "http://127.0.0.1:8080", "address of Insiste")
	flag.Parse()

	accepted := 0
	for i := range *count {
		name, secret := provider.Stripe, cmp.Or(os.Getenv("STRIPE_WEBHOOK_SECRET"), local.StripeSecret)
		if i%2 == 1 {
			name, secret = provider.Shopify, cmp.Or(os.Getenv("SHOPIFY_WEBHOOK_SECRET"), local.ShopifySecret)
		}
		h, body := fake.Notice(name, secret, "fake_"+rand.Text(), time.Now())
		if err := send(strings.TrimSuffix(*to, "/")+"/"+string(name), h, body); err != nil {
			fmt.Fprintln(os.Stderr, err)
			continue
		}
		accepted++
	}
	fmt.Printf("%d of %d accepted\n", accepted, *count)
	if accepted < *count {
		os.Exit(1)
	}
}

func send(url string, h http.Header, body []byte) error {
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header = h
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %s", url, res.Status)
	}
	return nil
}
