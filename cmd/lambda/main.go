package main

import (
	"context"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"strings"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-lambda-go/lambdaurl"
	"github.com/guttovms/insiste/internal/awsconn"
	"github.com/guttovms/insiste/internal/config"
	"github.com/guttovms/insiste/internal/delivery"
	"github.com/guttovms/insiste/internal/function"
	"github.com/guttovms/insiste/internal/history"
	"github.com/guttovms/insiste/internal/intake"
	"github.com/guttovms/insiste/internal/queue"
	"github.com/guttovms/insiste/internal/shop"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(context.Background(), os.Getenv("INSISTE_FUNCTION"), log); err != nil {
		log.Error("start", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, name string, log *slog.Logger) error {
	clients, err := awsconn.Function(ctx)
	if err != nil {
		return err
	}
	if name == "breaker" {
		lambda.Start(function.Breaker(clients.Lambda, strings.Split(os.Getenv("INSISTE_BREAKER_TARGETS"), ","), log))
		return nil
	}

	getenv, err := function.Secrets(ctx, clients.SSM, os.Getenv)
	if err != nil {
		return err
	}
	q := queue.New(clients.SQS, getenv("INSISTE_QUEUE_URL"))
	switch name {
	case "intake":
		providers, err := config.Providers(getenv)
		if err != nil {
			return err
		}
		lambdaurl.Start(&intake.Handler{Providers: providers, Queue: q, Now: time.Now, Log: log})
	case "shop":
		providers, err := config.Providers(getenv)
		if err != nil {
			return err
		}
		lambdaurl.Start(&shop.Shop{Providers: providers, Log: log})
	case "delivery":
		cfg, err := config.Load(getenv, false)
		if err != nil {
			return err
		}
		lambda.Start(function.Delivery(&delivery.Handler{
			Targets: cfg.Targets,
			History: history.New(clients.Dynamo, getenv("INSISTE_TABLE"), time.Now),
			Queue:   q,
			Client:  delivery.NewClient(),
			Policy:  cfg.Policy,
			Now:     time.Now,
			Random:  rand.Float64,
			Log:     log,
		}, log))
	default:
		return fmt.Errorf("unknown function %q", name)
	}
	return nil
}
