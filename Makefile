BINARY ?= bswarm
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "0.1.0")
LDFLAGS := -s -w -X main.Version=$(VERSION)
DIST_DIR ?= dist

.PHONY: build test cross-build package-release wheels release-artifacts clean

build:
	CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o bin/$(BINARY) ./cmd/bswarm

test:
	go test -v -race ./internal/swarm/... ./internal/mcp/... ./...

cross-build:
	@mkdir -p $(DIST_DIR)
	CGO_ENABLED=0 GOOS=darwin  GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o $(DIST_DIR)/$(BINARY)-darwin-arm64  ./cmd/bswarm
	CGO_ENABLED=0 GOOS=darwin  GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o $(DIST_DIR)/$(BINARY)-darwin-amd64  ./cmd/bswarm
	CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o $(DIST_DIR)/$(BINARY)-linux-amd64   ./cmd/bswarm
	CGO_ENABLED=0 GOOS=linux   GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o $(DIST_DIR)/$(BINARY)-linux-arm64   ./cmd/bswarm
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o $(DIST_DIR)/$(BINARY)-windows-amd64.exe ./cmd/bswarm
	CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o $(DIST_DIR)/$(BINARY)-windows-arm64.exe ./cmd/bswarm

package-release: cross-build
	sh scripts/package_release.sh "$(VERSION)" "$(DIST_DIR)" "$(DIST_DIR)/release"

wheels: cross-build
	python3 scripts/build_wheels.py --version "$(VERSION)" --dist-dir "$(DIST_DIR)" --out-dir "$(DIST_DIR)/wheels"

release-artifacts: package-release wheels

clean:
	rm -rf bin $(DIST_DIR)
