# Testing and test data

Tests and load tests run against **`liveauction_test`**, never the development
database. This matters more than it sounds: the suites create and delete accounts and
auctions by the hundred, and pointing them at development data quietly destroys
whatever you were looking at.

## Setup

```
make up          # Postgres and Redis
make db-setup    # creates liveauction_test and migrates it
```

`db-setup` is idempotent and runs automatically before `make test`. On a fresh Docker
volume the database is also created by `docker/initdb/01-create-test-db.sh`; the make
target exists for volumes that already exist, where Postgres skips init scripts.

## Running tests

```
make test        # everything, against liveauction_test
make test-unit   # only the pure tests, no database needed
```

`TEST_DATABASE_URL` overrides the target. `DATABASE_URL` is deliberately ignored by the
test helper — honouring it is exactly the mistake this setup prevents.

### The guard

`internal/testsupport` refuses to connect to a database whose name does not end in
`_test`:

```
refusing to run tests against database "liveauction": the name must end in "_test".
These tests create and delete rows; pointing them at development data destroys it.
```

That check is cheap and has already paid for itself once.

## Load tests

The k6 scripts and `cmd/loadtest` drive a running API, so the isolation has to come from
how the API is started rather than from the tests themselves:

```
make api-test                  # API on :8081 against liveauction_test
k6 run loadtest/mixed.js       # or ws-bid-storm.js, sse-soak.js
```

Running the load tests against an API pointed at the development database will fill your
catalogue with generated auctions. That is how 75 `k6 ...` listings once buried the
seeded data.

## If test data does leak into development

```
make clean-testdata   # removes generated auctions and accounts
make seed             # restores the twelve seeded lots
```

`clean-testdata` matches generated titles and `@test.local` addresses. Each statement
runs as its own transaction: bundling them means a foreign key failure on accounts rolls
back the auction deletes with it, which reports success while changing nothing.

## What the tests actually cover

| Package | Needs a database | What it proves |
| --- | --- | --- |
| `auction` | no | Bid minimums and the status machine |
| `realtime` | no | Hub routing, backpressure, presence, ticket lifecycle |
| `bid` | yes | Row locking under 50 concurrent bidders, idempotency, anti-sniping |
| `user` | yes | bcrypt, token rotation, reuse detection, timing safety |
| `lifecycle` | yes | Idempotent close, reserve prices, close racing a bid |

The database-backed ones cannot be faked: they exist to exercise `SELECT ... FOR UPDATE`
and `SKIP LOCKED`, which only Postgres implements.
