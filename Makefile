-include .env
POSTGRES_PASSWORD ?= devpassword
JWT_SECRET ?= dev-only-secret-do-not-use-in-production-32b
DATABASE_URL ?= postgres://liveauction:$(POSTGRES_PASSWORD)@localhost:5432/liveauction?sslmode=disable
export

.PHONY: up down migrate-up migrate-down generate seed api web test lint

up:
	docker compose up -d --wait

down:
	docker compose down

migrate-up:
	migrate -path backend/migrations -database "$$DATABASE_URL" up

migrate-down:
	migrate -path backend/migrations -database "$$DATABASE_URL" down 1

generate:
	cd backend && sqlc generate

seed:
	cd backend && go run ./cmd/seed

api:
	cd backend && go build -o bin/api ./cmd/api && exec ./bin/api

web:
	cd frontend && unset PORT && exec pnpm dev

test:
	cd backend && go test -race ./...

lint:
	cd backend && go vet ./...
	cd frontend && pnpm lint
