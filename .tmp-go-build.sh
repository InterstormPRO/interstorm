#!/usr/bin/env bash
set -uo pipefail
cd /home/aleksey/paca/services/api || exit 1
docker run --rm \
  -v /home/aleksey/paca/services/api:/src \
  -v paca-go-mod:/go/pkg/mod \
  -v paca-go-cache:/root/.cache/go-build \
  -e GOFLAGS=-mod=mod -e CGO_ENABLED=0 \
  -w /src golang:1.26-bookworm \
  sh -c "gofmt -l ./internal/platform/officeconvert ./internal/service/preview ./internal/config ./internal/apierr ./internal/transport/http/handler ./internal/transport/http/presenter ./internal/bootstrap; echo '--- gofmt done ---'; go build ./... && echo '--- build ok ---'" 2>&1 | tail -40
