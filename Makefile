.PHONY: proto test vet build up down web-dev

proto: ## regenerate gen/ from proto/ (needs buf, protoc-gen-go, protoc-gen-go-grpc on PATH)
	buf lint && buf generate

vet:
	go vet ./...

test:
	go test -race ./...

build:
	go build ./...

up:
	docker compose up --build

down:
	docker compose down -v

web-dev:
	cd web && pnpm install && pnpm dev
