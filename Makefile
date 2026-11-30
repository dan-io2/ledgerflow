.PHONY: test integration-test reconciliation-test frontend-test browser-test frontend-build fmt up down logs migrate

test:
	go test -race -coverprofile=coverage.out ./...

integration-test:
	go test -race -tags=integration ./integration/...

reconciliation-test:
	docker compose --profile test run --rm reconciliation-test

frontend-test:
	docker compose --profile test run --rm frontend-test

browser-test:
	docker compose --profile test run --rm browser-test

frontend-build:
	docker build --target builder -t ledgerflow-frontend-build-check ./frontend

fmt:
	gofmt -w $$(find cmd internal -name '*.go')

up:
	docker compose up --build

down:
	docker compose down

logs:
	docker compose logs -f

migrate:
	docker compose run --rm migrate
