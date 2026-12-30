VERSION        ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo 0.2.0-dev)
COMMIT         ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE           ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
ENGINE_VERSION ?= 1.98.8

LDFLAGS_CLI = -s -w -X github.com/skitvandarken/vextn-connect/internal/version.Version=$(VERSION) -X github.com/skitvandarken/vextn-connect/internal/version.Commit=$(COMMIT) -X github.com/skitvandarken/vextn-connect/internal/version.Date=$(DATE) -X github.com/skitvandarken/vextn-connect/internal/version.EngineVersion=$(ENGINE_VERSION)
LDFLAGS_GUI = -H=windowsgui $(LDFLAGS_CLI)

.PHONY: vet test assets build-win-amd64 build-win-arm64 build-win-cli-amd64 build-win-cli-arm64 build-linux-amd64 build-linux-arm64 build-all clean

vet:
	go vet ./...
	GOOS=linux GOARCH=amd64 go vet ./...
	GOOS=linux GOARCH=arm64 go vet ./...
	GOOS=windows GOARCH=amd64 go vet ./...
	GOOS=windows GOARCH=arm64 go vet ./...

test:
	go test -race -count=1 ./...

assets:
	go run ./scripts/gen-assets.go

build-win-amd64:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS_GUI)" -o dist/vextn-connect-windows-amd64.exe ./cmd/vextn-connect

build-win-arm64:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS_GUI)" -o dist/vextn-connect-windows-arm64.exe ./cmd/vextn-connect

build-win-cli-amd64:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS_CLI)" -o dist/vextn-connect-cli-windows-amd64.exe ./cmd/vextn-connect

build-win-cli-arm64:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS_CLI)" -o dist/vextn-connect-cli-windows-arm64.exe ./cmd/vextn-connect

build-linux-amd64:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS_CLI)" -o dist/vextn-connect-linux-amd64 ./cmd/vextn-connect

build-linux-arm64:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS_CLI)" -o dist/vextn-connect-linux-arm64 ./cmd/vextn-connect

build-all: build-win-amd64 build-win-arm64 build-win-cli-amd64 build-win-cli-arm64 build-linux-amd64 build-linux-arm64
	cd dist && sha256sum vextn-connect-windows-*.exe vextn-connect-cli-windows-*.exe vextn-connect-linux-* > SHA256SUMS.txt

clean:
	rm -rf dist bin
