.PHONY: test integration lint build contracts generate generate-providers seed-integration up down demo demo-linux stand smoke

test:
	go test -race ./...
integration:
	@test -n "$(TEST_DATABASE_URL)" || (echo 'TEST_DATABASE_URL is required'; exit 1)
	@test -n "$(TEST_NATS_URL)" || (echo 'TEST_NATS_URL is required'; exit 1)
	go test -race -count=1 ./...
lint:
	@test -z "$$(gofmt -l cmd internal contracts/assets.go migrations/migrate.go)"
	go vet ./...
build:
	go build -trimpath -o bin/platform ./cmd/platform
contracts:
	python3 scripts/contracts.py
	go test ./contracts ./internal/platform -run 'TestCanonical|TestAssessment|TestContract|TestEveryContract'
generate:
	protoc -I contracts/proto --go_out=. --go_opt=module=github.com/poligon/platform --go-grpc_out=. --go-grpc_opt=module=github.com/poligon/platform contracts/proto/poligon/control/v1/control.proto contracts/proto/poligon/tester/v2/tester.proto contracts/proto/poligon/delivery/v2/delivery.proto
	python3 scripts/contracts.py
up:
	docker compose up --build -d
down:
	docker compose down

generate-providers:
	sh scripts/generate_provider_client.sh
seed-integration:
	go run ./cmd/platform seed-integration

demo:
	go run ./cmd/frontend-demo

DEMO_GOARCH ?= amd64
demo-linux:
	CGO_ENABLED=0 GOOS=linux GOARCH=$(DEMO_GOARCH) go build -trimpath -ldflags='-s -w' -o bin/frontend-demo-linux-$(DEMO_GOARCH) ./cmd/frontend-demo

# The whole stand without Docker; see deploy/stand/README.md.
stand:
	python3 deploy/stand/run.py $(STAND_ARGS)
smoke:
	python3 deploy/stand/smoke.py
