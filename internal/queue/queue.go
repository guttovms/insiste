package queue

import (
	"context"
	"encoding/json"
	"math"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/guttovms/insiste/internal/event"
)

type Queue struct {
	api *sqs.Client
	url string
}

type Received struct {
	Message event.Message
	Receipt string
}

func New(api *sqs.Client, url string) *Queue { return &Queue{api: api, url: url} }

func (q *Queue) Send(ctx context.Context, m event.Message) error {
	body, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = q.api.SendMessage(ctx, &sqs.SendMessageInput{QueueUrl: &q.url, MessageBody: aws.String(string(body))})
	return err
}

func (q *Queue) Delay(ctx context.Context, receipt string, wait time.Duration) error {
	_, err := q.api.ChangeMessageVisibility(ctx, &sqs.ChangeMessageVisibilityInput{
		QueueUrl: &q.url, ReceiptHandle: &receipt, VisibilityTimeout: int32(math.Ceil(wait.Seconds())),
	})
	return err
}

func (q *Queue) Delete(ctx context.Context, receipt string) error {
	_, err := q.api.DeleteMessage(ctx, &sqs.DeleteMessageInput{QueueUrl: &q.url, ReceiptHandle: &receipt})
	return err
}

func (q *Queue) Receive(ctx context.Context, wait time.Duration) ([]Received, error) {
	out, err := q.api.ReceiveMessage(ctx, &sqs.ReceiveMessageInput{
		QueueUrl: &q.url, MaxNumberOfMessages: 10, WaitTimeSeconds: int32(wait.Seconds()),
	})
	if err != nil {
		return nil, err
	}
	batch := make([]Received, len(out.Messages))
	for i, m := range out.Messages {
		batch[i].Receipt = *m.ReceiptHandle
		if err := json.Unmarshal([]byte(*m.Body), &batch[i].Message); err != nil {
			return nil, err
		}
	}
	return batch, nil
}
