package function

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/aws/aws-sdk-go-v2/service/ssm/types"
	"github.com/guttovms/insiste/internal/event"
	"github.com/guttovms/insiste/internal/provider"
)

var quiet = slog.New(slog.DiscardHandler)

type handlerFunc func(m event.Message, receipt string) (bool, error)

func (f handlerFunc) Handle(_ context.Context, m event.Message, receipt string) (bool, error) {
	return f(m, receipt)
}

func record(t *testing.T, id string) events.SQSMessage {
	t.Helper()
	body, err := json.Marshal(event.Event{Provider: provider.Stripe, ID: id}.NewRound(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	return events.SQSMessage{MessageId: "m-" + id, ReceiptHandle: "r-" + id, Body: string(body)}
}

func TestOnlyFinishedMessagesLeaveTheQueue(t *testing.T) {
	handler := handlerFunc(func(m event.Message, receipt string) (bool, error) {
		if receipt != "r-"+m.ID {
			t.Errorf("%s came with the receipt %s", m.ID, receipt)
		}
		switch m.ID {
		case "delivered":
			return true, nil
		case "waiting":
			return false, nil
		}
		return false, errors.New("the database is down")
	})
	var logs bytes.Buffer
	out, err := Delivery(handler, slog.New(slog.NewJSONHandler(&logs, nil)))(t.Context(), events.SQSEvent{Records: []events.SQSMessage{
		record(t, "delivered"), record(t, "waiting"), record(t, "failed"),
		{MessageId: "m-unreadable", Body: `{"id": "Maria Exemplo`},
	}})
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, f := range out.BatchItemFailures {
		kept = append(kept, f.ItemIdentifier)
	}
	if want := []string{"m-waiting", "m-failed", "m-unreadable"}; !slices.Equal(kept, want) {
		t.Fatalf("got %v, want %v", kept, want)
	}
	if strings.Contains(logs.String(), "Maria") || !strings.Contains(logs.String(), "m-unreadable") {
		t.Fatalf("got %s", logs.String())
	}
}

type fakeLambda struct {
	broken  string
	stopped []string
}

func (f *fakeLambda) PutFunctionConcurrency(_ context.Context, in *lambda.PutFunctionConcurrencyInput, _ ...func(*lambda.Options)) (*lambda.PutFunctionConcurrencyOutput, error) {
	if *in.FunctionName == f.broken {
		return nil, errors.New("denied")
	}
	if *in.ReservedConcurrentExecutions == 0 {
		f.stopped = append(f.stopped, *in.FunctionName)
	}
	return nil, nil
}

func TestBreakerStopsEveryPublicFunction(t *testing.T) {
	api := &fakeLambda{}
	if err := Breaker(api, []string{"intake", "shop"}, quiet)(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(api.stopped, []string{"intake", "shop"}) {
		t.Fatalf("stopped %v", api.stopped)
	}
}

func TestBreakerGoesOnAfterAFailure(t *testing.T) {
	api := &fakeLambda{broken: "intake"}
	if err := Breaker(api, []string{"intake", "shop"}, quiet)(t.Context()); err == nil {
		t.Fatal("the failure was hidden")
	}
	if !slices.Equal(api.stopped, []string{"shop"}) {
		t.Fatalf("stopped %v", api.stopped)
	}
}

type fakeParameters map[string]string

func (f fakeParameters) GetParameters(_ context.Context, in *ssm.GetParametersInput, _ ...func(*ssm.Options)) (*ssm.GetParametersOutput, error) {
	if in.WithDecryption == nil || !*in.WithDecryption {
		return nil, errors.New("the secret would come encrypted")
	}
	out := &ssm.GetParametersOutput{}
	for _, name := range in.Names {
		if value, ok := f[name]; ok {
			out.Parameters = append(out.Parameters, types.Parameter{Name: &name, Value: &value})
		} else {
			out.InvalidParameters = append(out.InvalidParameters, name)
		}
	}
	return out, nil
}

func TestSecretsComeFromTheParameterStore(t *testing.T) {
	env := map[string]string{
		"STRIPE_WEBHOOK_SECRET_PARAMETER":  "/insiste/stripe",
		"SHOPIFY_WEBHOOK_SECRET_PARAMETER": "/insiste/shopify",
		"INSISTE_TABLE":                    "insiste",
	}
	getenv := func(key string) string { return env[key] }

	got, err := Secrets(t.Context(), fakeParameters{"/insiste/stripe": "s1", "/insiste/shopify": "s2"}, getenv)
	if err != nil {
		t.Fatal(err)
	}
	if got("STRIPE_WEBHOOK_SECRET") != "s1" || got("SHOPIFY_WEBHOOK_SECRET") != "s2" || got("INSISTE_TABLE") != "insiste" {
		t.Fatal("a value went to the wrong place")
	}

	_, err = Secrets(t.Context(), fakeParameters{"/insiste/stripe": "s1"}, getenv)
	if err == nil || !strings.Contains(err.Error(), "/insiste/shopify") {
		t.Fatalf("got %v, want the name of the missing parameter", err)
	}
}
