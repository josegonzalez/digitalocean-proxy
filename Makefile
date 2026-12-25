.PHONY: build
build:
	go build ./...

.PHONY: vet
vet:
	go vet ./...

.PHONY: test
test:
	go test -race ./...

.PHONY: schema
schema:
	go run . schema --output schema.json

.PHONY: lint
lint:
	golangci-lint run
