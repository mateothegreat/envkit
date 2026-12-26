VERSION ?= $(shell git describe --tags --exact-match 2>/dev/null || git describe --tags --always --dirty 2>/dev/null)

release:
	git tag $(shell svu minor)
	$(MAKE) install-cli

install-cli:
	go build -ldflags "-X main.version=$(VERSION)" -o $(shell go env GOPATH)/bin/envkit ./cmd/envkit

test:
	gotestsum --format testname --watch --watch-clear .