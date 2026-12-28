#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
mkdir -p build
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -tags lambda.norpc -trimpath -buildvcs=false -ldflags "-s -w" -o build/bootstrap ./cmd/lambda
rm -f build/lambda.zip
zip -qj build/lambda.zip build/bootstrap
