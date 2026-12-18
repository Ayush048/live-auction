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

# Load tests create accounts and auctions that otherwise pile up in the dev catalogue.
# Seeded data is left alone.
#
# Each statement runs as its own transaction: bundling them means one failure rolls
# back the lot. Auctions go first so the accounts behind them stop being referenced,
# and accounts are only removed once nothing points at them.
clean-testdata:
	@docker compose exec -T postgres psql -U liveauction -d liveauction -q \
	  -c "DELETE FROM auctions WHERE seller_id IN (SELECT id FROM users WHERE email ~ '@test\.local$$');" \
	  -c "DELETE FROM auctions WHERE title ~ '^(k6|Load|P5|Lifecycle lot|Test lot|Replay cap|cross|reserve)';" \
	  -c "DELETE FROM bids WHERE bidder_id IN (SELECT id FROM users WHERE email ~ '@test\.local$$');" \
	  -c "DELETE FROM users u WHERE u.email ~ '@test\.local$$' \
	        AND NOT EXISTS (SELECT 1 FROM auctions a WHERE a.seller_id = u.id OR a.current_winner_id = u.id) \
	        AND NOT EXISTS (SELECT 1 FROM bids b WHERE b.bidder_id = u.id);" \
	  -c "SELECT count(*) AS auctions_remaining FROM auctions;"

api:
	cd backend && go build -o bin/api ./cmd/api && exec ./bin/api

web:
	cd frontend && unset PORT && exec pnpm dev

test:
	cd backend && go test -race ./...

lint:
	cd backend && go vet ./...
	cd frontend && pnpm lint
