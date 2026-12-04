default: build

build:
	go build -o terraform-provider-twelvehappy .

test:
	go test ./... -timeout 5m

vet:
	go vet ./...

lint:
	golangci-lint run

# The pages in docs/ come from the schemas and examples/ (internal/docs).
docs:
	go run ./tools/gendocs

# Needs a real Pro test organization: see internal/provider/acceptance_test.go.
testacc:
	TF_ACC=1 go test ./internal/provider -run TestAcc -v -timeout 30m

sweep:
	go test ./internal/provider -v -sweep=12happy -timeout 30m

.PHONY: default build test vet lint docs testacc sweep
