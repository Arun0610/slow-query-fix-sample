-- Synthetic data: 100,000 customers and 3,000,000 orders over three years.
-- setseed() plus fixed dates make every run produce the same rows.
SET TIME ZONE 'UTC';
SET max_parallel_workers_per_gather = 0;
SELECT setseed(0.42);

INSERT INTO customers (name, email, country, created_at)
SELECT f || ' ' || l,
       lower(f) || '.' || lower(l) || i || '@example.com',
       (ARRAY['IN','US','GB','DE','AU','SG'])[1 + floor(random() * 6)::int],
       timestamptz '2023-12-01' - random() * interval '365 days'
FROM (
    SELECT i,
           (ARRAY['Asha','Ben','Chitra','Daniel','Elena','Farid','Grace','Hiro','Isha','Jonas'])[1 + floor(random() * 10)::int] AS f,
           (ARRAY['Patel','Smith','Iyer','Muller','Garcia','Khan','Brown','Tanaka','Rao','Olsen'])[1 + floor(random() * 10)::int] AS l
    FROM generate_series(1, 100000) i
) s
ORDER BY i;

-- Orders arrive roughly in time order, as they would in a real system.
-- About 85% are delivered and 3% are pending.
INSERT INTO orders (customer_id, status, total_cents, note, created_at)
SELECT 1 + floor(random() * 100000)::bigint,
       CASE WHEN r < 0.85 THEN 'delivered'
            WHEN r < 0.91 THEN 'shipped'
            WHEN r < 0.95 THEN 'processing'
            WHEN r < 0.98 THEN 'pending'
            ELSE 'cancelled' END,
       500 + floor(random() * 50000)::int,
       CASE WHEN random() < 0.3 THEN 'Leave with the front desk if nobody answers.' ELSE '' END,
       date_trunc('second', timestamptz '2023-12-01'
           + (i / 3000000.0) * interval '1095 days'
           + random() * interval '1 hour')
FROM (SELECT i, random() AS r FROM generate_series(1, 3000000) i) s
ORDER BY i;

VACUUM (ANALYZE) customers;
VACUUM (ANALYZE) orders;
