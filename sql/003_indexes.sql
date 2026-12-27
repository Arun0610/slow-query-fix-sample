-- CONCURRENTLY avoids blocking writes while the indexes build.
-- It can't run inside a transaction block.
CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- Unfiltered and date-range lists, newest first.
CREATE INDEX CONCURRENTLY IF NOT EXISTS orders_created_idx
    ON orders (created_at DESC, id DESC);

-- Lists filtered by status: equality column first, then the sort order.
CREATE INDEX CONCURRENTLY IF NOT EXISTS orders_status_created_idx
    ON orders (status, created_at DESC, id DESC);

-- Orders of the customers found by an email search. Also covers the foreign key.
CREATE INDEX CONCURRENTLY IF NOT EXISTS orders_customer_created_idx
    ON orders (customer_id, created_at DESC, id DESC);

-- Substring search. A B-tree can't serve LIKE '%term%'; a trigram index can.
CREATE INDEX CONCURRENTLY IF NOT EXISTS customers_email_trgm_idx
    ON customers USING gin (email gin_trgm_ops);

ANALYZE customers;
ANALYZE orders;
