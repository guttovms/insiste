package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"github.com/guttovms/insiste/internal/event"
	"github.com/guttovms/insiste/internal/history"
)

var ErrUsage = errors.New("usage: insiste [-local] list | show <event> | resend <event>")

type History interface {
	Get(ctx context.Context, key string) (*history.Record, error)
	Open(ctx context.Context) ([]history.Record, error)
	Attempts(ctx context.Context, key string) ([]history.Attempt, error)
	Content(ctx context.Context, key string) (event.Event, error)
}

type Sender interface {
	Send(ctx context.Context, m event.Message) error
}

type CLI struct {
	History History
	Queue   Sender
	Now     func() time.Time
	Out     io.Writer
}

func (c CLI) Run(ctx context.Context, args []string) error {
	switch {
	case len(args) == 1 && args[0] == "list":
		return c.list(ctx)
	case len(args) == 2 && args[0] == "show":
		return c.show(ctx, args[1])
	case len(args) == 2 && args[0] == "resend":
		return c.resend(ctx, args[1])
	}
	return ErrUsage
}

func (c CLI) list(ctx context.Context) error {
	open, err := c.History.Open(ctx)
	if err != nil {
		return err
	}
	if len(open) == 0 {
		_, err := fmt.Fprintln(c.Out, "Nothing pending.")
		return err
	}
	w := tabwriter.NewWriter(c.Out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "EVENT\tSTATE\tRECEIVED")
	for _, r := range open {
		fmt.Fprintf(w, "%s\t%s\t%s\n", r.Key, r.State, r.ReceivedAt.Format(time.RFC3339))
	}
	return w.Flush()
}

func (c CLI) show(ctx context.Context, key string) error {
	rec, err := c.find(ctx, key)
	if err != nil {
		return err
	}
	attempts, err := c.History.Attempts(ctx, key)
	if err != nil {
		return err
	}
	fmt.Fprintf(c.Out, "%s  %s  received %s\n\n", rec.Key, rec.State, rec.ReceivedAt.Format(time.RFC3339))
	w := tabwriter.NewWriter(c.Out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ATTEMPT\tAT\tSTATUS\tFAILURE\tTOOK")
	for _, a := range attempts {
		fmt.Fprintf(w, "%d\t%s\t%d\t%s\t%s\n", a.Number, a.At.Format(time.RFC3339), a.Status, a.Failure, a.Took.Round(time.Millisecond))
	}
	return w.Flush()
}

func (c CLI) resend(ctx context.Context, key string) error {
	rec, err := c.find(ctx, key)
	if err != nil {
		return err
	}
	if rec.State == history.Pending && !rec.Abandoned(c.Now()) {
		return fmt.Errorf("%s is still pending, Insiste will keep trying", key)
	}
	e, err := c.History.Content(ctx, key)
	if err != nil {
		return err
	}
	if err := c.Queue.Send(ctx, e.NewRound(c.Now())); err != nil {
		return err
	}
	_, err = fmt.Fprintf(c.Out, "%s is back in the queue.\n", key)
	return err
}

func (c CLI) find(ctx context.Context, key string) (*history.Record, error) {
	rec, err := c.History.Get(ctx, key)
	if err == nil && rec == nil {
		err = fmt.Errorf("%s: %w", key, history.ErrNotFound)
	}
	return rec, err
}
