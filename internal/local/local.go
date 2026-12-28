package local

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/guttovms/insiste/internal/awsconn"
	"github.com/guttovms/insiste/internal/delivery"
	"github.com/guttovms/insiste/internal/history"
	"github.com/guttovms/insiste/internal/queue"
)

const (
	SQSURL        = "http://127.0.0.1:9324"
	DynamoURL     = "http://127.0.0.1:8000"
	Name          = "insiste"
	StripeSecret  = "whsec_only_for_this_computer"
	ShopifySecret = "shopify_only_for_this_computer"
)

func Setup(ctx context.Context, c awsconn.Clients, name string, visibility time.Duration) (string, error) {
	_, err := c.Dynamo.CreateTable(ctx, &dynamodb.CreateTableInput{
		TableName:   &name,
		BillingMode: types.BillingModePayPerRequest,
		AttributeDefinitions: []types.AttributeDefinition{
			{AttributeName: aws.String("pk"), AttributeType: types.ScalarAttributeTypeS},
			{AttributeName: aws.String("sk"), AttributeType: types.ScalarAttributeTypeS},
			{AttributeName: aws.String("open"), AttributeType: types.ScalarAttributeTypeS},
			{AttributeName: aws.String("received_at"), AttributeType: types.ScalarAttributeTypeS},
		},
		KeySchema: []types.KeySchemaElement{
			{AttributeName: aws.String("pk"), KeyType: types.KeyTypeHash},
			{AttributeName: aws.String("sk"), KeyType: types.KeyTypeRange},
		},
		GlobalSecondaryIndexes: []types.GlobalSecondaryIndex{{
			IndexName: aws.String(history.OpenIndex),
			KeySchema: []types.KeySchemaElement{
				{AttributeName: aws.String("open"), KeyType: types.KeyTypeHash},
				{AttributeName: aws.String("received_at"), KeyType: types.KeyTypeRange},
			},
			Projection: &types.Projection{ProjectionType: types.ProjectionTypeInclude, NonKeyAttributes: []string{"state"}},
		}},
	})
	var exists *types.ResourceInUseException
	if err != nil && !errors.As(err, &exists) {
		return "", err
	}
	out, err := c.SQS.CreateQueue(ctx, &sqs.CreateQueueInput{
		QueueName: &name,
		Attributes: map[string]string{
			"VisibilityTimeout":      strconv.Itoa(int(visibility.Seconds())),
			"MessageRetentionPeriod": strconv.Itoa(14 * 24 * 60 * 60),
		},
	})
	if err != nil {
		return "", err
	}
	return *out.QueueUrl, nil
}

func Work(ctx context.Context, q *queue.Queue, h *delivery.Handler, log *slog.Logger) {
	for ctx.Err() == nil {
		batch, err := q.Receive(ctx, time.Second)
		if err != nil && ctx.Err() == nil {
			log.Error("receive", "error", err)
			if len(batch) == 0 {
				time.Sleep(time.Second)
			}
		}
		var group sync.WaitGroup
		for _, r := range batch {
			group.Go(func() {
				done, err := h.Handle(ctx, r.Message, r.Receipt)
				if done {
					err = q.Delete(ctx, r.Receipt)
				}
				if err != nil && ctx.Err() == nil {
					log.Error("handle", "event", r.Message.Key(), "error", err)
				}
			})
		}
		group.Wait()
	}
}
