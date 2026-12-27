package orders

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func TestCursorRoundTrip(t *testing.T) {
	in := Cursor{time.Date(2026, 5, 1, 2, 3, 4, 567000, time.UTC), 99}
	out, err := DecodeCursor(in.Encode())
	if err != nil || !out.CreatedAt.Equal(in.CreatedAt) || out.ID != in.ID {
		t.Fatalf("got %+v, %v", out, err)
	}
	for _, s := range []string{"!!", "bm9wZQ", "MS54"} {
		if _, err := DecodeCursor(s); !errors.Is(err, ErrBadRequest) {
			t.Errorf("%q: want bad request, got %v", s, err)
		}
	}
}

func testDB(t *testing.T) *sql.DB {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL not set")
	}
	db, err := Open(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// The fix must not change results: walk pages of both versions side by side.
func TestV2ReturnsSameRowsAsV1(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	day := func(s string) time.Time { d, _ := time.Parse(time.DateOnly, s); return d }
	for name, f := range map[string]Filter{
		"none":       {},
		"status":     {Status: "pending"},
		"email":      {Email: "Asha.Patel77"},
		"wildcard":   {Email: "a_h"},
		"dates":      {From: day("2025-03-01"), To: day("2025-03-01")},
		"everything": {Status: "delivered", Email: "khan1", From: day("2024-01-01"), To: day("2026-01-31")},
	} {
		t.Run(name, func(t *testing.T) {
			var cur *Cursor
			for page := 1; page <= 4; page++ {
				a, err := ListV1(ctx, db, f, page)
				if err != nil {
					t.Fatal(err)
				}
				b, err := ListV2(ctx, db, f, cur)
				if err != nil {
					t.Fatal(err)
				}
				if len(a.Orders) != len(b.Orders) {
					t.Fatalf("page %d: %d rows vs %d", page, len(a.Orders), len(b.Orders))
				}
				for i := range a.Orders {
					if a.Orders[i] != b.Orders[i] {
						t.Fatalf("page %d row %d: %+v vs %+v", page, i, a.Orders[i], b.Orders[i])
					}
				}
				if b.NextCursor == "" {
					if a.Total > int64(page*PageSize) {
						t.Fatalf("stopped at page %d of %d rows", page, a.Total)
					}
					return
				}
				cur, _ = DecodeCursor(b.NextCursor)
			}
		})
	}
}

func TestBadInput(t *testing.T) {
	h := Handler(testDB(t))
	for _, u := range []string{
		"/v1/orders?page=0", "/v1/orders?page=x", "/v2/orders?cursor=%21", "/v2/orders?email=ab",
		"/v2/orders?status=nope", "/v2/orders?from=yesterday",
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", u, nil))
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: got %d", u, w.Code)
		}
	}
}
