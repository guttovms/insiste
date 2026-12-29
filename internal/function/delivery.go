package function

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"

	"github.com/aws/aws-lambda-go/events"
	"github.com/guttovms/insiste/internal/event"
)

type Handler interface {
	Handle(ctx context.Context, m event.Message, receipt string) (bool, error)
}

func Delivery(h Handler, log *slog.Logger) func(context.Context, events.SQSEvent) (events.SQSEventResponse, error) {
	return func(ctx context.Context, batch events.SQSEvent) (events.SQSEventResponse, error) {
		done := make([]bool, len(batch.Records))
		var group sync.WaitGroup
		for i, r := range batch.Records {
			group.Go(func() {
				var m event.Message
				if json.Unmarshal([]byte(r.Body), &m) != nil {
					log.ErrorContext(ctx, "unreadable", "message", r.MessageId)
					return
				}
				var err error
				if done[i], err = h.Handle(ctx, m, r.ReceiptHandle); err != nil {
					log.ErrorContext(ctx, "handle", "event", m.Key(), "error", err)
				}
			})
		}
		group.Wait()

		var out events.SQSEventResponse
		for i, r := range batch.Records {
			if !done[i] {
				out.BatchItemFailures = append(out.BatchItemFailures, events.SQSBatchItemFailure{ItemIdentifier: r.MessageId})
			}
		}
		return out, nil
	}
}
