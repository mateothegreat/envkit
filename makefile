VERSION ?= $(shell git describe --tags --exact-match 2>/dev/null || git describe --tags --always --dirty 2>/dev/null)

release:
	$(eval VERSION := $(shell svu minor))
	./scripts/update-version.sh $(VERSION)
	git add cmd/envkit/version.go
	git commit -m "release: bump version to $(VERSION)"
	git tag $(VERSION)
	git push origin main
	git push --tags
	$(MAKE) install-cli

install-cli:
	go build -o $(shell go env GOPATH)/bin/envkit ./cmd/envkit

test:
	gotestsum --format testname --watch --watch-clear .
