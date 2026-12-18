-include .env
POSTGRES_PASSWORD ?= devpassword
JWT_SECRET ?= dev-only-secret-do-not-use-in-production-32b
DATABASE_URL ?= postgres://liveauction:$(POSTGRES_PASSWORD)@localhost:5432/liveauction?sslmode=disable
# Tests and load tests use their own database so they can never touch development data.
TEST_DATABASE_URL ?= postgres://liveauction:$(POSTGRES_PASSWORD)@localhost:5432/liveauction_test?sslmode=disable
export

.PHONY: secret up down db-setup migrate-up migrate-down migrate-test generate seed api api-test web test test-unit lint clean-testdata

# Generates a production JWT secret. Rotating it invalidates every existing
# session, which is the point when you suspect one has leaked.
secret:
	@openssl rand -base64 48

up:
	docker compose up -d --wait

down:
	docker compose down

# Creates the test database on a volume that already exists. New volumes get it from
# docker/initdb instead.
db-setup:
	@docker compose exec -T postgres psql -U liveauction -d liveauction -tAc \
	  "SELECT 1 FROM pg_database WHERE datname = 'liveauction_test'" | grep -q 1 \
	  || docker compose exec -T postgres createdb -U liveauction liveauction_test
	@$(MAKE) --no-print-directory migrate-test
	@echo "test database ready: liveauction_test"

migrate-up:
	migrate -path backend/migrations -database "$$DATABASE_URL" up

migrate-test:
	@migrate -path backend/migrations -database "$$TEST_DATABASE_URL" up 2>&1 | grep -v "no change" || true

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

# Runs against liveauction_test, never the development database. testsupport refuses
# to connect to anything whose name does not end in _test.
test: db-setup
	cd backend && go test -race ./...

# Just the pure tests, for when Postgres is not running.
test-unit:
	cd backend && go test -race ./internal/auction/ ./internal/realtime/

# An API pointed at the test database, for running the k6 scripts and cmd/loadtest
# without filling the development catalogue with generated auctions.
api-test: db-setup
	cd backend && go build -o bin/api ./cmd/api && \
	  DATABASE_URL="$$TEST_DATABASE_URL" PPROF_ENABLED=true PORT=8081 exec ./bin/api

lint:
	cd backend && go vet ./...
	cd frontend && pnpm lint
