#!/usr/bin/env bash
set -uo pipefail
cd /home/aleksey/paca/services/api || exit 1
docker run --rm \
  -v /home/aleksey/paca/services/api:/src \
  -v paca-go-mod:/go/pkg/mod \
  -v paca-go-cache:/root/.cache/go-build \
  -e GOFLAGS=-mod=mod -e CGO_ENABLED=0 \
  -w /src golang:1.26-bookworm \
  sh -c "gofmt -w ./internal/platform/officeconvert ./internal/service/preview ./internal/config ./internal/apierr ./internal/transport/http/handler ./internal/transport/http/presenter ./internal/bootstrap && go vet ./internal/platform/officeconvert ./internal/service/preview ./internal/config ./internal/transport/http/handler ./internal/transport/http/presenter ./internal/bootstrap && go test ./internal/platform/officeconvert ./internal/service/preview ./internal/config ./internal/transport/http/handler ./internal/transport/http/presenter" 2>&1 | tail -30
