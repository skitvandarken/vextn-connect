VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo 0.1.0-dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)

LDFLAGS_CLI = -s -w -X github.com/skitvandarken/vextn-connect/internal/version.Version=$(VERSION) -X github.com/skitvandarken/vextn-connect/internal/version.Commit=$(COMMIT) -X github.com/skitvandarken/vextn-connect/internal/version.Date=$(DATE)
LDFLAGS_GUI = -H=windowsgui $(LDFLAGS_CLI)

.PHONY: vet test assets build-win-amd64 build-win-arm64 build-cli-amd64 build-all clean

vet:
	go vet ./...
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

build-cli-amd64:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS_CLI)" -o dist/vextn-connect-cli-windows-amd64.exe ./cmd/vextn-connect

build-all: build-win-amd64 build-win-arm64
	cd dist && sha256sum vextn-connect-windows-*.exe > SHA256SUMS.txt

clean:
	rm -rf dist bin
