install-cli:
	go build -o $(shell go env GOPATH)/bin/envkit ./cmd/envkit

test:
	gotestsum --format testname --watch --watch-clear .