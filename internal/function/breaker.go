package function

import (
	"context"
	"errors"
	"log/slog"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
)

type Concurrency interface {
	PutFunctionConcurrency(context.Context, *lambda.PutFunctionConcurrencyInput, ...func(*lambda.Options)) (*lambda.PutFunctionConcurrencyOutput, error)
}

func Breaker(api Concurrency, targets []string, log *slog.Logger) func(context.Context) error {
	return func(ctx context.Context) error {
		var failed []error
		for _, target := range targets {
			_, err := api.PutFunctionConcurrency(ctx, &lambda.PutFunctionConcurrencyInput{
				FunctionName: &target, ReservedConcurrentExecutions: aws.Int32(0),
			})
			log.WarnContext(ctx, "breaker", "target", target, "stopped", err == nil, "error", err)
			failed = append(failed, err)
		}
		return errors.Join(failed...)
	}
}
