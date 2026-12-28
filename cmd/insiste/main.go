package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/guttovms/insiste/internal/awsconn"
	"github.com/guttovms/insiste/internal/cli"
	"github.com/guttovms/insiste/internal/history"
	"github.com/guttovms/insiste/internal/local"
	"github.com/guttovms/insiste/internal/queue"
)

func main() {
	onThisComputer := flag.Bool("local", false, "use the local queue and database")
	flag.Usage = func() { fmt.Fprintln(os.Stderr, cli.ErrUsage) }
	flag.Parse()
	if err := run(context.Background(), *onThisComputer, flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, onThisComputer bool, args []string) error {
	clients := awsconn.Local(local.SQSURL, local.DynamoURL)
	queueURL, table := local.SQSURL+"/000000000000/"+local.Name, local.Name
	if !onThisComputer {
		queueURL, table = os.Getenv("INSISTE_QUEUE_URL"), os.Getenv("INSISTE_TABLE")
		if queueURL == "" || table == "" {
			return errors.New("set INSISTE_QUEUE_URL and INSISTE_TABLE, or use -local")
		}
		var err error
		if clients, err = awsconn.Profile(ctx); err != nil {
			return err
		}
	}
	return cli.CLI{
		History: history.New(clients.Dynamo, table, time.Now),
		Queue:   queue.New(clients.SQS, queueURL),
		Now:     time.Now,
		Out:     os.Stdout,
	}.Run(ctx, args)
}
