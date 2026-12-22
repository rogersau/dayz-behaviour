.PHONY: test run sandbox simulate fmt vet

test:
	go test ./...

run:
	go run ./cmd/ingestd

sandbox:
	go run ./cmd/sandboxd

simulate:
	go run ./cmd/simulate

fmt:
	gofmt -w ./cmd ./internal ./pkg

vet:
	go vet ./...
