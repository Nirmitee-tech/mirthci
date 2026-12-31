.PHONY: test cover lint build engines-up engines-down test-integration
test:              ## Unit tests against the in-memory fake engine (seconds)
	go test -count=1 ./...
cover:             ## Unit tests with line coverage of internal/
	go test -count=1 -coverpkg=./internal/... -coverprofile=cover.out ./internal/...
	go tool cover -func=cover.out | tail -1
lint:
	gofmt -l . | (! grep .) && go vet ./... && go vet -tags integration ./test/...
build:
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X github.com/Nirmitee-tech/mirthci/internal/cli.Version=$(or $(VERSION),dev)" -o bin/mirthci ./cmd/mirthci
engines-up:        ## Start the two test engines in Docker
	sh scripts/engines-up.sh
engines-down:      ## Remove the two test engines
	sh scripts/engines-down.sh
test-integration:  ## The scenarios on real engines. Resets the test engines. About one minute.
	go test -count=1 -tags integration -timeout 20m -v ./test/integration/
