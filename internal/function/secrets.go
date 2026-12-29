package function

import (
	"context"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
)

type Parameters interface {
	GetParameters(context.Context, *ssm.GetParametersInput, ...func(*ssm.Options)) (*ssm.GetParametersOutput, error)
}

// Secrets returns a getenv that reads X from the parameter named in X_PARAMETER.
func Secrets(ctx context.Context, api Parameters, getenv func(string) string) (func(string) string, error) {
	keys := map[string]string{}
	var names []string
	for _, key := range []string{"STRIPE_WEBHOOK_SECRET", "SHOPIFY_WEBHOOK_SECRET"} {
		if name := getenv(key + "_PARAMETER"); name != "" {
			keys[name] = key
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return getenv, nil
	}
	out, err := api.GetParameters(ctx, &ssm.GetParametersInput{Names: names, WithDecryption: aws.Bool(true)})
	if err != nil {
		return nil, err
	}
	if len(out.InvalidParameters) > 0 {
		return nil, fmt.Errorf("missing parameters: %s", strings.Join(out.InvalidParameters, ", "))
	}
	secrets := map[string]string{}
	for _, p := range out.Parameters {
		secrets[keys[*p.Name]] = *p.Value
	}
	return func(key string) string {
		if value, ok := secrets[key]; ok {
			return value
		}
		return getenv(key)
	}, nil
}
