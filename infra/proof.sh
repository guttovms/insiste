#!/usr/bin/env bash
# Usage: infra/proof.sh [notices] [time to send them] [seconds closed] [seconds to recover]
set -euo pipefail
cd "$(dirname "$0")/.."
count=${1:-1000} over=${2:-2h30m} closed=${3:-18000} recover=${4:-4200}
export AWS_PROFILE=insiste AWS_REGION=us-east-1 AWS_PAGER=""

dir=build/proof
mkdir -p build
mkdir "$dir"

now() { date -u +%Y-%m-%dT%H:%M:%SZ; }
secret() { aws ssm get-parameter --name "/insiste/$1-webhook-secret" --with-decryption --query Parameter.Value --output text; }
shop() { aws lambda put-function-concurrency --function-name insiste-shop --reserved-concurrent-executions "$1" >/dev/null; }
wait_until() { while [ "$(date +%s)" -lt "$1" ]; do sleep 1; done; }

url=$(terraform -chdir=infra/app output -raw intake_url)
stripe=$(secret stripe)
shopify=$(secret shopify)
go build -o build/send ./cmd/send

trap 'shop 10' EXIT
shop 0
now >"$dir/closed"
from=$(date +%s)
echo "closed at $(cat "$dir/closed")"

STRIPE_WEBHOOK_SECRET=$stripe SHOPIFY_WEBHOOK_SECRET=$shopify \
  build/send -to "$url" -n "$count" -over "$over" -record "$dir/sent.tsv" || echo "some notices were refused"

wait_until $((from + closed))
now >"$dir/opened"
shop 10
trap - EXIT
echo "open at $(cat "$dir/opened")"
wait_until $(($(date +%s) + recover))

aws logs filter-log-events --log-group-name /aws/lambda/insiste-shop --start-time "${from}000" \
  --filter-pattern '{ $.msg = "accepted" }' --query 'events[].message' --output json >"$dir/accepted.json"
aws cloudwatch get-metric-statistics --namespace AWS/SQS --metric-name ApproximateNumberOfMessagesNotVisible \
  --dimensions Name=QueueName,Value=insiste --start-time "$(cat "$dir/closed")" --end-time "$(now)" \
  --period 60 --statistics Maximum --query Datapoints --output json >"$dir/queue.json"
go run ./cmd/proof -dir "$dir" | tee "$dir/report.txt"
