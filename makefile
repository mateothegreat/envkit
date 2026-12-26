VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null)

install-cli:
	go build -ldflags "-X main.version=$(VERSION)" -o $(shell go env GOPATH)/bin/envkit ./cmd/envkit

test:
	gotestsum --format testname --watch --watch-clear .