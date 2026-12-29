package main

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/guttovms/insiste/internal/fake"
	"github.com/guttovms/insiste/internal/local"
	"github.com/guttovms/insiste/internal/provider"
)

var client = &http.Client{Timeout: 30 * time.Second}

func main() {
	count := flag.Int("n", 10, "how many fake notices to send")
	to := flag.String("to", "http://127.0.0.1:8080", "address of Insiste")
	over := flag.Duration("over", 0, "spread the notices over this time")
	record := flag.String("record", "", "file that receives the time and the name of each accepted notice")
	flag.Parse()

	list := io.Discard
	if *record != "" {
		file, err := os.Create(*record)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		list = file
	}

	accepted, start := 0, time.Now()
	for i := range *count {
		time.Sleep(time.Until(start.Add(*over * time.Duration(i) / time.Duration(*count))))
		name, secret := provider.Stripe, cmp.Or(os.Getenv("STRIPE_WEBHOOK_SECRET"), local.StripeSecret)
		if i%2 == 1 {
			name, secret = provider.Shopify, cmp.Or(os.Getenv("SHOPIFY_WEBHOOK_SECRET"), local.ShopifySecret)
		}
		id := "fake_" + rand.Text()
		h, body := fake.Notice(name, secret, id, time.Now())
		if err := send(strings.TrimSuffix(*to, "/")+"/"+string(name), h, body); err != nil {
			fmt.Fprintln(os.Stderr, err)
			continue
		}
		accepted++
		if _, err := fmt.Fprintf(list, "%s\t%s/%s\n", time.Now().UTC().Format(time.RFC3339Nano), name, id); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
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
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %s", url, res.Status)
	}
	return nil
}
