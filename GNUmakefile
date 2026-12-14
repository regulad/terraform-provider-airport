default: fmt lint build generate

build:
	go build -v ./...

install: build
	go install -v ./...

lint:
	golangci-lint run

# Formats the examples and generates docs/ from them, the templates and the
# provider's schema, which OpenTofu reports.
generate:
	cd tools; go generate ./...

docs-validate:
	sh tools/docs.sh validate

fmt:
	golangci-lint fmt

# The unit tests, and the schema checks of every resource.
test:
	go test -v -cover -timeout=120s ./...

# The live tests, against a real base station: see internal/acp/live_test.go
# and dryrun_test.go. They change nothing.
testlive:
	AIRPORT_LIVE=1 go test -v -count=1 -run '^TestLive' ./internal/acp/

# The live write tests, which change a real base station and put it back: see
# internal/acp/write_test.go.
testlivewrite:
	AIRPORT_LIVE_WRITE=1 go test -v -count=1 -run '^TestLiveWrite' ./internal/acp/

.PHONY: default build install lint generate docs-validate fmt test testlive testlivewrite
