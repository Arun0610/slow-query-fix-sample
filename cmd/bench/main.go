// Command bench measures both endpoints with and without the indexes and
// writes results/results.json plus the EXPLAIN ANALYZE output of each query.
//
// It drops and recreates the indexes, so point it at the sample database only.
package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"example.com/slow-query-fix/internal/orders"
)

const (
	warmup      = 3
	requests    = 40
	loadWorkers = 8
	loadTime    = 10 * time.Second
	insertRows  = 100_000
)

type scenario struct {
	Key, Name string
	Filter    orders.Filter
	Page      int
}

func day(s string) time.Time {
	d, err := time.Parse(time.DateOnly, s)
	must(err)
	return d
}

var scenarios = []scenario{
	{"status", "Pending orders, first page", orders.Filter{Status: "pending"}, 1},
	{"deep", "Delivered orders, page 2,000", orders.Filter{Status: "delivered"}, 2000},
	{"email", "Email search", orders.Filter{Email: "asha.patel77"}, 1},
	{"week", "One week of orders", orders.Filter{From: day("2026-03-02"), To: day("2026-03-08")}, 1},
}

type timing struct {
	P50 float64 `json:"p50_ms"`
	P95 float64 `json:"p95_ms"`
}

type load struct {
	PerSecond float64 `json:"requests_per_second"`
	timing
}

type report struct {
	Server      string                       `json:"server"`
	CPUs        int                          `json:"cpus"`
	Go          string                       `json:"go"`
	Orders      int64                        `json:"orders"`
	Customers   int64                        `json:"customers"`
	Requests    int                          `json:"requests_per_case"`
	Latency     map[string]map[string]timing `json:"latency"`      // scenario -> variant
	Load        map[string]map[string]load   `json:"load"`         // scenario -> variant
	InsertMs    map[string]float64           `json:"insert_ms"`    // 100k rows, median of 3
	IndexBytes  map[string]int64             `json:"index_bytes"`  // new indexes only
	TableBytes  int64                        `json:"orders_bytes"` // heap only
	Description string                       `json:"note"`
}

func main() {
	ctx := context.Background()
	dsn := os.Getenv("DATABASE_URL")
	db, err := orders.Open(ctx, dsn)
	must(err)
	defer db.Close()
	srv := httptest.NewServer(orders.Handler(db))
	defer srv.Close()
	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: loadWorkers}}

	r := report{
		CPUs: runtime.NumCPU(), Go: runtime.Version(), Requests: requests,
		Latency: map[string]map[string]timing{}, Load: map[string]map[string]load{},
		InsertMs: map[string]float64{}, IndexBytes: map[string]int64{},
		Description: "Synthetic data. Sample project, not client work.",
	}
	scan(db, "SELECT split_part(version(), ' on ', 1)", &r.Server)
	scan(db, "SELECT count(*) FROM orders", &r.Orders)
	scan(db, "SELECT count(*) FROM customers", &r.Customers)
	scan(db, "SELECT pg_relation_size('orders')", &r.TableBytes)

	// Work out matching URLs for both versions and check they agree.
	psql(dsn, "sql/003_indexes.sql")
	urls := map[string][2]string{}
	cursors := map[string]*orders.Cursor{}
	for _, s := range scenarios {
		if s.Page > 1 {
			prev, err := orders.ListV1(ctx, db, s.Filter, s.Page-1)
			must(err)
			last := prev.Orders[len(prev.Orders)-1]
			cursors[s.Key] = &orders.Cursor{CreatedAt: last.CreatedAt, ID: last.ID}
		}
		a, err := orders.ListV1(ctx, db, s.Filter, s.Page)
		must(err)
		b, err := orders.ListV2(ctx, db, s.Filter, cursors[s.Key])
		must(err)
		if len(a.Orders) == 0 || !reflect.DeepEqual(a.Orders, b.Orders) {
			log.Fatalf("%s: the two versions return different rows", s.Key)
		}
		q := query(s.Filter)
		v1 := srv.URL + "/v1/orders?" + q.Encode() + "&page=" + strconv.Itoa(s.Page)
		if c := cursors[s.Key]; c != nil {
			q.Set("cursor", c.Encode())
		}
		urls[s.Key] = [2]string{v1, srv.URL + "/v2/orders?" + q.Encode()}
		r.Latency[s.Key], r.Load[s.Key] = map[string]timing{}, map[string]load{}
	}

	must(os.MkdirAll("results/plans", 0o755))
	for _, state := range []string{"no_index", "indexed"} {
		if state == "no_index" {
			psql(dsn, "sql/003_indexes_down.sql")
		} else {
			psql(dsn, "sql/003_indexes.sql")
		}
		for _, s := range scenarios {
			for i, v := range []string{"v1", "v2"} {
				variant := v + "_" + state
				r.Latency[s.Key][variant] = measure(client, urls[s.Key][i])
				log.Printf("%-7s %-12s p50 %.1f ms", s.Key, variant, r.Latency[s.Key][variant].P50)
				if variant == "v1_no_index" || variant == "v2_indexed" {
					r.Load[s.Key][variant] = hammer(client, urls[s.Key][i])
				}
			}
			var plans bytes.Buffer
			if state == "no_index" {
				q, args := orders.CountSQLV1(s.Filter)
				explain(db, &plans, "Count query", q, args)
				q, args = orders.ListSQLV1(s.Filter, s.Page)
				explain(db, &plans, "Page query (followed by one customer lookup per row)", q, args)
				save("results/plans/"+s.Key+"_before.txt", plans.Bytes())
			} else {
				q, args := orders.ListSQLV2(s.Filter, cursors[s.Key])
				explain(db, &plans, "The only query", q, args)
				save("results/plans/"+s.Key+"_after.txt", plans.Bytes())
			}
		}
	}

	// What the indexes cost.
	rows, err := db.Query(`SELECT indexrelname, pg_relation_size(indexrelid) FROM pg_stat_user_indexes
		WHERE indexrelname LIKE 'orders_%_idx' OR indexrelname LIKE 'customers_%_idx'`)
	must(err)
	for rows.Next() {
		var n string
		var b int64
		must(rows.Scan(&n, &b))
		r.IndexBytes[n] = b
	}
	must(rows.Err())
	r.InsertMs["indexed"] = insertCost(db)
	psql(dsn, "sql/003_indexes_down.sql")
	r.InsertMs["no_index"] = insertCost(db)
	_, err = db.Exec("VACUUM ANALYZE orders")
	must(err)
	psql(dsn, "sql/003_indexes.sql")

	out, err := json.MarshalIndent(r, "", "  ")
	must(err)
	save("results/results.json", append(out, '\n'))
}

func query(f orders.Filter) url.Values {
	q := url.Values{}
	if f.Status != "" {
		q.Set("status", f.Status)
	}
	if f.Email != "" {
		q.Set("email", f.Email)
	}
	if !f.From.IsZero() {
		q.Set("from", f.From.Format(time.DateOnly))
	}
	if !f.To.IsZero() {
		q.Set("to", f.To.Format(time.DateOnly))
	}
	return q
}

func get(c *http.Client, u string) float64 {
	start := time.Now()
	res, err := c.Get(u)
	must(err)
	_, err = io.Copy(io.Discard, res.Body)
	must(err)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		log.Fatalf("%s: status %d", u, res.StatusCode)
	}
	return float64(time.Since(start).Microseconds()) / 1000
}

// measure sends requests one at a time, after a warm-up.
func measure(c *http.Client, u string) timing {
	for range warmup {
		get(c, u)
	}
	ms := make([]float64, requests)
	for i := range ms {
		ms[i] = get(c, u)
	}
	return percentiles(ms)
}

// hammer keeps loadWorkers requests in flight for loadTime.
func hammer(c *http.Client, u string) load {
	var mu sync.Mutex
	var wg sync.WaitGroup
	var all []float64
	start := time.Now()
	for range loadWorkers {
		wg.Go(func() {
			var ms []float64
			for time.Since(start) < loadTime {
				ms = append(ms, get(c, u))
			}
			mu.Lock()
			all = append(all, ms...)
			mu.Unlock()
		})
	}
	wg.Wait()
	return load{float64(len(all)) / time.Since(start).Seconds(), percentiles(all)}
}

func percentiles(ms []float64) timing {
	slices.Sort(ms)
	at := func(p int) float64 { return ms[(len(ms)*p+99)/100-1] } // nearest rank
	return timing{at(50), at(95)}
}

func explain(db *sql.DB, w io.Writer, title, q string, args []any) {
	fmt.Fprintf(w, "-- %s\n-- parameters: %v\n%s\n\n", title, args, q)
	rows, err := db.Query("EXPLAIN (ANALYZE, BUFFERS) "+q, args...)
	must(err)
	defer rows.Close()
	for rows.Next() {
		var line string
		must(rows.Scan(&line))
		fmt.Fprintln(w, line)
	}
	must(rows.Err())
	fmt.Fprintln(w)
}

// insertCost times a 100k-row insert, rolled back. Median of three.
func insertCost(db *sql.DB) float64 {
	var ms []float64
	for range 3 {
		tx, err := db.Begin()
		must(err)
		start := time.Now()
		_, err = tx.Exec(`INSERT INTO orders (customer_id, status, total_cents, created_at)
			SELECT 1 + i % 100000, 'pending', 1000, timestamptz '2026-12-01' + i * interval '1 second'
			FROM generate_series(1, $1::int) i`, insertRows)
		must(err)
		ms = append(ms, float64(time.Since(start).Milliseconds()))
		must(tx.Rollback())
	}
	slices.Sort(ms)
	return ms[1]
}

func scan(db *sql.DB, q string, dst any) { must(db.QueryRow(q).Scan(dst)) }

func psql(dsn, file string) {
	out, err := exec.Command("psql", dsn, "-v", "ON_ERROR_STOP=1", "-q", "-f", file).CombinedOutput()
	if err != nil {
		log.Fatalf("%s: %v\n%s", file, err, strings.TrimSpace(string(out)))
	}
}

func save(path string, b []byte) { must(os.WriteFile(path, b, 0o644)) }

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
