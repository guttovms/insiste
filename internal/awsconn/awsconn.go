package awsconn

import (
	"context"
	"errors"
	"os"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
)

const profile = "insiste"

type Clients struct {
	SQS    *sqs.Client
	Dynamo *dynamodb.Client
	SSM    *ssm.Client
	Lambda *lambda.Client
}

func Profile(ctx context.Context) (Clients, error) {
	cfg, err := config.LoadDefaultConfig(ctx, config.WithSharedConfigProfile(profile))
	if err != nil {
		return Clients{}, err
	}
	return Clients{SQS: sqs.NewFromConfig(cfg), Dynamo: dynamodb.NewFromConfig(cfg)}, nil
}

// Function uses the role of the running Lambda function, so it refuses to run anywhere else.
func Function(ctx context.Context) (Clients, error) {
	if os.Getenv("AWS_LAMBDA_FUNCTION_NAME") == "" {
		return Clients{}, errors.New("this program only runs inside AWS Lambda")
	}
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return Clients{}, err
	}
	return Clients{
		SQS:    sqs.NewFromConfig(cfg),
		Dynamo: dynamodb.NewFromConfig(cfg),
		SSM:    ssm.NewFromConfig(cfg),
		Lambda: lambda.NewFromConfig(cfg),
	}, nil
}

func Local(sqsURL, dynamoURL string) Clients {
	cfg := aws.Config{
		Region:      "us-east-1",
		Credentials: credentials.NewStaticCredentialsProvider("local", "local", ""),
	}
	return Clients{
		SQS:    sqs.NewFromConfig(cfg, func(o *sqs.Options) { o.BaseEndpoint = &sqsURL }),
		Dynamo: dynamodb.NewFromConfig(cfg, func(o *dynamodb.Options) { o.BaseEndpoint = &dynamoURL }),
	}
}
