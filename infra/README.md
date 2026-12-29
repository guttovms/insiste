# Infrastructure

Two Terraform stacks in `us-east-1`.

- `account` is applied by hand, once: state bucket, GitHub access, one role per function, budget and alert emails.
- `app` is deployed by GitHub Actions on every merge to `main`: functions, queues, table and the breaker. Its role cannot change IAM roles and has no direct access to secrets or notices. That is not a wall: whoever can push to `main`, or holds its credentials, can still reach them by changing the code of a function or who may call it. The branch is the real protection.

Every command names its profile. Nothing here uses `default`.

## First time

`infra/account/terraform.tfvars` (ignored by git) holds `account_id`, `alert_email` and `github_repo_id`.

```bash
cd infra/account
printf 'terraform {\n  backend "local" {}\n}\n' > bootstrap_override.tf
AWS_PROFILE=insiste terraform init
AWS_PROFILE=insiste terraform apply
bucket=$(AWS_PROFILE=insiste terraform output -raw state_bucket)
rm bootstrap_override.tf
AWS_PROFILE=insiste terraform init -migrate-state -backend-config="bucket=$bucket"
```

## Secrets

The value goes from the generator to Parameter Store without touching the screen or the shell history.

```bash
printf 'whsec_%s' "$(openssl rand -hex 24)" | aws ssm put-parameter --profile insiste --region us-east-1 \
  --name /insiste/stripe-webhook-secret --type SecureString --value file:///dev/stdin
printf '%s' "$(openssl rand -hex 32)" | aws ssm put-parameter --profile insiste --region us-east-1 \
  --name /insiste/shopify-webhook-secret --type SecureString --value file:///dev/stdin
```

A running function keeps the old value until it restarts.

## Limit of the account

The intake and the shop reserve 10 executions each, and AWS wants 100 more left free. That room is what lets the breaker run during an abuse, so an account with a lower limit needs an increase first, which is free:

```bash
code=$(aws service-quotas list-service-quotas --profile insiste --region us-east-1 --service-code lambda \
  --query "Quotas[?QuotaName=='Concurrent executions'].QuotaCode" --output text)
aws service-quotas request-service-quota-increase --profile insiste --region us-east-1 \
  --service-code lambda --quota-code "$code" --desired-value 1000
```

A deploy never changes the reservation of a function that already exists. To change it, edit the code and run the command in "Reopen after the breaker" with the new number.

## Address of the intake

The deploy log does not show it, because anyone who knows it can make enough calls to trip the breaker.

```bash
AWS_PROFILE=insiste terraform -chdir=infra/app output -raw intake_url
```

## Reopen after the breaker

More than 600 calls in one hour stop the intake and the shop, and send an email. A deploy does not reopen them. Wait until both alarms return to `OK`, because an alarm only acts when its state changes.

```bash
aws cloudwatch describe-alarms --profile insiste --region us-east-1 --alarm-name-prefix insiste- \
  --query 'MetricAlarms[].[AlarmName,StateValue]' --output text
for name in intake shop; do
  aws lambda put-function-concurrency --profile insiste --region us-east-1 --function-name insiste-$name \
    --reserved-concurrent-executions 10
done
```

## Remove the application

```bash
AWS_PROFILE=insiste terraform -chdir=infra/app destroy
```

The history goes with it. The next deploy creates everything again, with new addresses.
