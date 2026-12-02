# POSIX-sh compatible Makefile.
#
# The executable suffix is empty by default; override it on Windows, e.g.:
#   make build EXE=.exe
VERSION ?= dev
EXE :=

BIN_DIR := bin
BUILD_FLAGS := -trimpath -ldflags "-s -w -X main.version=$(VERSION)"

.PHONY: all web build user test fmt lint clean

all: web build

web:
	@if [ ! -d web/node_modules ]; then (cd web && npm install); fi
	cd web && npm run build

build:
	@mkdir -p $(BIN_DIR)
	go build $(BUILD_FLAGS) -o $(BIN_DIR)/ptunnel-server$(EXE) ./cmd/ptunnel-server
	go build $(BUILD_FLAGS) -o $(BIN_DIR)/ptunnel-client$(EXE) ./cmd/ptunnel-client
	go build $(BUILD_FLAGS) -o $(BIN_DIR)/ptunnel-user$(EXE) ./cmd/ptunnel-user

# Cross-compile the user binary for Windows/macOS/Linux (intent preserved:
# use the shell script where available, PowerShell on Windows without bash).
user:
	@if command -v bash >/dev/null 2>&1; then \
		VERSION=$(VERSION) bash ./scripts/build-user.sh; \
	elif command -v powershell >/dev/null 2>&1; then \
		powershell -NoProfile -ExecutionPolicy Bypass -File scripts/build-user.ps1 -Version $(VERSION); \
	else \
		echo "Neither bash nor powershell found; cannot build user binaries" >&2; \
		exit 1; \
	fi

test:
	go test -race -count=1 ./...

fmt:
	gofmt -w .

lint:
	@unformatted="$$(gofmt -l .)"; \
	if [ -n "$$unformatted" ]; then \
		echo "The following files are not gofmt-formatted:"; \
		echo "$$unformatted"; \
		exit 1; \
	fi
	go vet ./...
	@if command -v golangci-lint >/dev/null 2>&1; then \
		golangci-lint run ./...; \
	else \
		echo "golangci-lint not found; skipping golangci-lint run"; \
	fi

clean:
	rm -rf $(BIN_DIR)