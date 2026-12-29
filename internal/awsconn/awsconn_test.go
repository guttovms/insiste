package awsconn

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/aws/aws-sdk-go-v2/config"
)

func awsFiles(t *testing.T, content string) {
	path := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AWS_CONFIG_FILE", path)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "none"))
}

func TestNeverFallsBackToAnotherAccount(t *testing.T) {
	awsFiles(t, "[default]\nregion = us-east-1\naws_access_key_id = other\naws_secret_access_key = other\n")
	t.Setenv("AWS_PROFILE", "default")
	t.Setenv("AWS_ACCESS_KEY_ID", "other")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "other")

	_, err := Profile(t.Context())
	var missing config.SharedConfigProfileNotExistError
	if !errors.As(err, &missing) {
		t.Fatalf("got %v, want a missing profile", err)
	}
}

func TestUsesTheProjectProfileEvenWithOtherKeysInTheEnvironment(t *testing.T) {
	awsFiles(t, "[profile insiste]\nregion = us-east-1\naws_access_key_id = ours\naws_secret_access_key = ours\n")
	t.Setenv("AWS_ACCESS_KEY_ID", "other")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "other")

	clients, err := Profile(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	keys, err := clients.SQS.Options().Credentials.Retrieve(t.Context())
	if err != nil || keys.AccessKeyID != "ours" {
		t.Fatalf("got %q, %v", keys.AccessKeyID, err)
	}
}

func TestFunctionRefusesToRunOutsideLambda(t *testing.T) {
	t.Setenv("AWS_LAMBDA_FUNCTION_NAME", "")
	if _, err := Function(t.Context()); err == nil {
		t.Fatal("outside Lambda it would use the default account")
	}
}
