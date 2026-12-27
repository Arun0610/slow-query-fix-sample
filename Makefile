export DATABASE_URL ?= postgres://sample:sample@localhost:5433/orders_sample?sslmode=disable
PSQL = psql "$(DATABASE_URL)" -v ON_ERROR_STOP=1

.PHONY: seed indexes drop-indexes api bench test
seed:         ; $(PSQL) -f sql/001_schema.sql -f sql/002_seed.sql
indexes:      ; $(PSQL) -f sql/003_indexes.sql
drop-indexes: ; $(PSQL) -f sql/003_indexes_down.sql
api:          ; go run ./cmd/api
# Drops and recreates the indexes itself, so it measures both states.
bench:        ; go run ./cmd/bench
test:         ; go test ./...
