package main

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"os"
	"os/signal"
	"time"

	"github.com/guttovms/insiste/internal/awsconn"
	"github.com/guttovms/insiste/internal/config"
	"github.com/guttovms/insiste/internal/delivery"
	"github.com/guttovms/insiste/internal/history"
	"github.com/guttovms/insiste/internal/intake"
	"github.com/guttovms/insiste/internal/local"
	"github.com/guttovms/insiste/internal/queue"
	"github.com/guttovms/insiste/internal/shop"
	"github.com/guttovms/insiste/internal/tracing/export"
)

const (
	intakeAddress = "127.0.0.1:8080"
	shopAddress   = "127.0.0.1:8081"
)

var defaults = map[string]string{
	"STRIPE_WEBHOOK_SECRET":  local.StripeSecret,
	"STRIPE_TARGET_URL":      "http://" + shopAddress + "/stripe",
	"SHOPIFY_WEBHOOK_SECRET": local.ShopifySecret,
	"SHOPIFY_TARGET_URL":     "http://" + shopAddress + "/shopify",
	"INSISTE_WAITS":          "2s,5s,10s,20s",
	"INSISTE_DEADLINE":       "10m",
}

func main() {
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, log); err != nil {
		log.Error("stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, log *slog.Logger) error {
	cfg, err := config.Load(func(key string) string {
		if value := os.Getenv(key); value != "" {
			return value
		}
		return defaults[key]
	}, true)
	if err != nil {
		return err
	}
	if os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") != "" {
		stop, err := export.Start(ctx, "insiste", log)
		if err != nil {
			return err
		}
		defer stop()
	}
	clients := awsconn.Local(local.SQSURL, local.DynamoURL)
	queueURL, err := setup(ctx, clients)
	if err != nil {
		return err
	}
	q := queue.New(clients.SQS, queueURL)

	failed := make(chan error, 2)
	serve := func(address string, h http.Handler) {
		server := &http.Server{Addr: address, Handler: h, ReadHeaderTimeout: 5 * time.Second}
		context.AfterFunc(ctx, func() { server.Close() })
		if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			failed <- err
		}
	}
	go serve(intakeAddress, &intake.Handler{Providers: cfg.Providers, Queue: q, Now: time.Now, Log: log})
	go serve(shopAddress, &shop.Shop{Providers: cfg.Providers, Controls: true, Log: log})
	go local.Work(ctx, q, &delivery.Handler{
		Targets: cfg.Targets,
		History: history.New(clients.Dynamo, local.Name, time.Now),
		Queue:   q,
		Client:  delivery.NewClient(),
		Policy:  cfg.Policy,
		Now:     time.Now,
		Random:  rand.Float64,
		Log:     log,
	}, log)
	log.Info("ready", "insiste", "http://"+intakeAddress, "shop", "http://"+shopAddress)

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
		return nil
	}
}

func setup(ctx context.Context, clients awsconn.Clients) (string, error) {
	var url string
	var err error
	for range 10 {
		if url, err = local.Setup(ctx, clients, local.Name, 30*time.Second); err == nil || ctx.Err() != nil {
			break
		}
		time.Sleep(time.Second)
	}
	return url, err
}
