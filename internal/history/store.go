package history

import (
	"context"
	"errors"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/guttovms/insiste/internal/event"
)

const (
	OpenIndex = "open"

	keepFor     = 30 * 24 * time.Hour
	stateItem   = "STATE"
	contentItem = "CONTENT"
	attemptItem = "ATTEMPT#"
	sortable    = "2006-01-02T15:04:05.000Z"
)

type values = map[string]types.AttributeValue

type Store struct {
	api   *dynamodb.Client
	table string
	now   func() time.Time
}

func New(api *dynamodb.Client, table string, now func() time.Time) *Store {
	return &Store{api: api, table: table, now: now}
}

func (s *Store) Get(ctx context.Context, key string) (*Record, error) {
	var rec Record
	found, err := s.read(ctx, key, stateItem, &rec)
	if err != nil || !found {
		return nil, err
	}
	return &rec, nil
}

func (s *Store) Content(ctx context.Context, key string) (event.Event, error) {
	var e event.Event
	found, err := s.read(ctx, key, contentItem, &e)
	if err == nil && !found {
		err = ErrNotFound
	}
	return e, err
}

func (s *Store) Create(ctx context.Context, m event.Message) (Record, error) {
	now := s.now().UTC()
	rec := Record{
		Key: m.Key(), State: Pending, Round: m.Round, RoundAt: m.StartedAt,
		ReceivedAt: m.ReceivedAt, UpdatedAt: now, NextAt: now, ExpiresAt: m.ReceivedAt.Add(keepFor).Unix(),
	}
	if err := s.put(ctx, rec, contentItem, m.Event, nil); err != nil {
		return Record{}, err
	}
	return rec, s.put(ctx, rec, stateItem, rec, aws.String("attribute_not_exists(pk)"))
}

func (s *Store) Reopen(ctx context.Context, seen Record, m event.Message) (Record, error) {
	rec := seen
	rec.State, rec.Round, rec.RoundAt, rec.Attempts = Pending, m.Round, m.StartedAt, 0
	return s.resume(ctx, seen, rec)
}

func (s *Store) Resume(ctx context.Context, seen Record) (Record, error) {
	return s.resume(ctx, seen, seen)
}

func (s *Store) resume(ctx context.Context, seen, rec Record) (Record, error) {
	rec.UpdatedAt = s.now().UTC()
	rec.NextAt = rec.UpdatedAt
	return rec, s.update(ctx, seen, rec)
}

func (s *Store) Save(ctx context.Context, seen, next Record, a Attempt) error {
	next.UpdatedAt = s.now().UTC()
	if err := s.update(ctx, seen, next); err != nil {
		return err
	}
	return s.put(ctx, next, attemptItem+a.At.UTC().Format(sortable)+"#"+a.Round, a, nil)
}

func (s *Store) Attempts(ctx context.Context, key string) ([]Attempt, error) {
	out, err := s.api.Query(ctx, &dynamodb.QueryInput{
		TableName:              &s.table,
		KeyConditionExpression: aws.String("pk = :pk AND begins_with(sk, :sk)"),
		ExpressionAttributeValues: values{
			":pk": text(key),
			":sk": text(attemptItem),
		},
	})
	if err != nil {
		return nil, err
	}
	var attempts []Attempt
	return attempts, attributevalue.UnmarshalListOfMaps(out.Items, &attempts)
}

func (s *Store) Open(ctx context.Context) ([]Record, error) {
	pages := dynamodb.NewQueryPaginator(s.api, &dynamodb.QueryInput{
		TableName:                 &s.table,
		IndexName:                 aws.String(OpenIndex),
		KeyConditionExpression:    aws.String("#open = :yes"),
		ExpressionAttributeNames:  map[string]string{"#open": "open"},
		ExpressionAttributeValues: values{":yes": text("yes")},
	})
	var open []Record
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		var records []Record
		if err := attributevalue.UnmarshalListOfMaps(page.Items, &records); err != nil {
			return nil, err
		}
		open = append(open, records...)
	}
	return open, nil
}

func (s *Store) read(ctx context.Context, key, sort string, into any) (bool, error) {
	out, err := s.api.GetItem(ctx, &dynamodb.GetItemInput{
		TableName:      &s.table,
		Key:            values{"pk": text(key), "sk": text(sort)},
		ConsistentRead: aws.Bool(true),
	})
	if err != nil || out.Item == nil {
		return false, err
	}
	return true, attributevalue.UnmarshalMap(out.Item, into)
}

func (s *Store) put(ctx context.Context, rec Record, sort string, content any, condition *string) error {
	item, err := attributevalue.MarshalMap(content)
	if err != nil {
		return err
	}
	item["pk"], item["sk"] = text(rec.Key), text(sort)
	if item["expires_at"], err = attributevalue.Marshal(rec.ExpiresAt); err != nil {
		return err
	}
	if sort == stateItem {
		item["open"] = text("yes")
	}
	_, err = s.api.PutItem(ctx, &dynamodb.PutItemInput{TableName: &s.table, Item: item, ConditionExpression: condition})
	return changed(err)
}

func (s *Store) update(ctx context.Context, seen, rec Record) error {
	set, err := attributevalue.MarshalMap(map[string]any{
		":state": rec.State, ":round": rec.Round, ":attempts": rec.Attempts, ":updated": rec.UpdatedAt, ":next": rec.NextAt,
		":roundAt": rec.RoundAt, ":seenState": seen.State, ":seenRound": seen.Round, ":seenNext": seen.NextAt,
	})
	if err != nil {
		return err
	}
	expression := "SET #state = :state, #round = :round, #attempts = :attempts, #updated = :updated, #next = :next, #roundAt = :roundAt"
	if rec.State == Delivered {
		expression += " REMOVE #open"
	} else {
		expression += ", #open = :yes"
		set[":yes"] = text("yes")
	}
	_, err = s.api.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:                 &s.table,
		Key:                       values{"pk": text(rec.Key), "sk": text(stateItem)},
		UpdateExpression:          &expression,
		ConditionExpression:       aws.String("#state = :seenState AND #round = :seenRound AND #next = :seenNext"),
		ExpressionAttributeValues: set,
		ExpressionAttributeNames: map[string]string{
			"#state": "state", "#round": "round", "#roundAt": "round_at", "#attempts": "attempts", "#updated": "updated_at", "#next": "next_at", "#open": "open",
		},
	})
	return changed(err)
}

func changed(err error) error {
	var failed *types.ConditionalCheckFailedException
	if errors.As(err, &failed) {
		return ErrChanged
	}
	return err
}

func text(s string) types.AttributeValue { return &types.AttributeValueMemberS{Value: s} }
