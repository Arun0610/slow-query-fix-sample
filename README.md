# Slow query fix

> **Sample project, not client work.** The data is synthetic. The timings are real measurements from the benchmark in this repository.

A Go endpoint lists orders from a PostgreSQL table with 3,000,000 rows. The first version takes 213 to 565 ms. The fixed version returns the same rows in about 1 ms.

## Results

Median response time over HTTP, 40 requests per case, sent one at a time after a warm-up. The 95th percentile is in brackets.

| Request | Before | After | Faster |
|---|--:|--:|--:|
| Pending orders, first page | 213 ms (260) | 0.84 ms (1.00) | 255× |
| Delivered orders, page 2,000 | 565 ms (709) | 0.87 ms (1.04) | 648× |
| Email search | 312 ms (359) | 1.35 ms (1.63) | 232× |
| One week of orders | 387 ms (546) | 0.68 ms (0.80) | 573× |

With 8 requests in flight at once:

| Request | Before | After |
|---|--:|--:|
| Pending orders, first page | 4.7 requests/s | 2,801 requests/s |
| Delivered orders, page 2,000 | 1.5 requests/s | 2,711 requests/s |
| Email search | 3.1 requests/s | 1,337 requests/s |
| One week of orders | 2.4 requests/s | 3,197 requests/s |

### Indexes alone were not enough

Median ms for each combination:

| Request | Neither | Indexes only | New queries only | Both |
|---|--:|--:|--:|--:|
| Pending orders, first page | 213 | 13.9 | 105 | **0.84** |
| Delivered orders, page 2,000 | 565 | 192 | 676 | **0.87** |
| Email search | 312 | 77 | 122 | **1.35** |
| One week of orders | 387 | 429 | 99 | **0.68** |

The week filter shows why. The old query converts `created_at` to a date in the `WHERE` clause, so PostgreSQL can't use an index on that column. Adding one didn't help until the query changed.

The full `EXPLAIN (ANALYZE, BUFFERS)` output for every case is in [`results/plans`](results/plans), and the raw numbers are in [`results/results.json`](results/results.json).

## What was slow, and the fix

| Problem in [`v1.go`](internal/orders/v1.go) | Fix in [`v2.go`](internal/orders/v2.go) |
|---|---|
| No index for the filters or the sort order | Indexes that match both: `(status, created_at DESC, id DESC)` and two more |
| `OFFSET 99950` reads and discards every earlier row | Keyset pagination: continue after the last row seen |
| `created_at` converted to a date in the filter | A range on the plain column: `>= start AND < end` |
| `LIKE '%term%'` scans every customer | A trigram index (`pg_trgm`) |
| One extra query per order to get its customer | One `JOIN` |
| `count(*)` of all matches on every request | Fetch one extra row to learn if there is a next page |
| `SELECT *` | Only the columns the response uses |

## What the fix costs

- **Disk:** the four indexes take 368 MB. The orders table itself is 264 MB.
- **Writes:** inserting 100,000 orders went from 0.44 s to 0.95 s.
- **Features:** the new endpoint has no total count and can't jump straight to page 2,000. It only goes to the next page. If a screen needs a total, an estimate or a cached count is usually enough.
- **Search:** the email search needs at least 3 characters, because shorter terms can't use the trigram index.

## Run it yourself

You need Go 1.25 or later, `psql`, `make` and Docker (or your own PostgreSQL 16, with `DATABASE_URL` set).

```sh
docker compose up -d
make seed       # 100,000 customers and 3,000,000 orders
make bench      # measures before and after, writes results/ (a few minutes)
make test       # checks that both versions return the same rows
make api        # http://localhost:8080
```

`make bench` drops and recreates the indexes, so only point it at this sample database.

- Slow: `GET /v1/orders?status=pending&page=1`
- Fixed: `GET /v2/orders?status=pending`, then add `&cursor=<next_cursor>` from the response

Both accept `status`, `email`, `from` and `to` (dates like `2026-03-02`).

## How it was measured

PostgreSQL 16.16 with default settings and Go 1.27.5, on a Linux machine with 2 CPU cores. The database, API and benchmark client shared that machine, so there is no network delay in these numbers. Caches were warm. Your numbers will differ, but the plans should look alike.

## Results page

https://arun0610.github.io/slow-query-fix-sample/
