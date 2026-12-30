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

## Alerts

Each one sends an email when it starts, and nothing when it ends. The numbers are on the `insiste` dashboard of CloudWatch.

| Alarm | What happened | What to do |
|---|---|---|
| `insiste-intake-calls`, `insiste-shop-calls` | Too many calls in one hour | "Reopen after the breaker" |
| `insiste-gave-up` | A notice was not delivered in 3 days | `insiste list`, fix the shop, `insiste resend` |
| `insiste-dead` | A message was received 150 times | Read the log of the delivery, fix the cause, redrive the queue |
| `insiste-delivery-error` | The delivery stopped or wrote an error | Read its log. The messages stay in the queue |
| `insiste-intake-error` | The intake answered 5xx | Read its log. Stripe or Shopify will try again |
| `insiste-too-large` | A notice above 350 KB, compressed, was refused | Get it from the dashboard of Stripe or Shopify |
| `insiste-forged` | Five bad signatures in one hour | Check whether the secret changed |

Reading metrics with `GetMetricData` is always charged. Use `get-metric-statistics`, and do not share the dashboard.

## Proof

Closes the shop, sends fake notices, opens the shop again and compares what was sent with what the shop accepted. The full run takes a little over 6 hours, and the computer must stay awake. Keep the lid open: `caffeinate` does not stop a laptop from sleeping when it closes.

More than 600 deliveries arrive in the first hour after the shop opens, which would trip the breaker. Raise the limit first, and do not merge anything until the end, because a deploy brings the old limit back.

```bash
infra/build.sh
export AWS_PROFILE=insiste TF_VAR_account_id=$(aws sts get-caller-identity --profile insiste --query Account --output text)
terraform -chdir=infra/app apply -var calls_per_hour=2000
caffeinate -is infra/proof.sh
```

Wait at least two hours after the report before bringing the limit back. The alarm adds up the last hour, but when that hour has no calls it uses the one before, and the old limit would trip the breaker if it reached the deliveries of the recovery. AWS does not document how far back it goes: two hours is what we measured, once.

```bash
terraform -chdir=infra/app apply
```

The report and the chart are in `build/proof`. The script refuses to run while that folder exists.

## Remove the application

```bash
AWS_PROFILE=insiste terraform -chdir=infra/app destroy
```

The history goes with it. The next deploy creates everything again, with new addresses.
