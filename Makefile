# gitts build tooling.
#   make build   - static binary into bin/gitts
#   make test    - unit tests
#   make race    - unit tests with the race detector (what CI runs)
#   make lint    - golangci-lint (needs: go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest)
#   make install - copy the binary to ~/.local/bin/gitts (same path as the old Bash script)

GO      ?= go
BIN     ?= bin/gitts
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/atif-1402/gitts/internal/cli.Version=$(VERSION)

.PHONY: build test race vet fmt fmt-check lint run install clean ci

build:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/gitts

test:
	$(GO) test ./...

race:
	$(GO) test -race ./...

vet:
	$(GO) vet ./...

fmt:
	gofmt -w -l .

fmt-check:
	@out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

lint:
	golangci-lint run ./...

# ci runs the same checks as .github/workflows/ci.yml (build-test job).
# Keep in sync with CI. Requires golangci-lint v2.16.0.
ci: fmt-check vet
	CGO_ENABLED=0 $(GO) build -trimpath -o /tmp/gitts ./cmd/gitts
	$(GO) test -race -count=1 ./...
	@echo "golangci-lint version (want v2.16.0):"; golangci-lint version || true
	golangci-lint run ./...

run: build
	$(BIN)

install: build
	install -Dm755 $(BIN) $(HOME)/.local/bin/gitts

clean:
	rm -rf bin
