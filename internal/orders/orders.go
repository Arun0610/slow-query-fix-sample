// Package orders holds the same "list orders" feature twice: V1 is the slow
// version and V2 is the fixed one. Sample project, not client work.
package orders

import (
	"context"
	"database/sql"
	"errors"
	"time"

	_ "github.com/lib/pq"
)

const PageSize = 50

var ErrBadRequest = errors.New("bad request")

type Customer struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

type Order struct {
	ID         int64     `json:"id"`
	Status     string    `json:"status"`
	TotalCents int       `json:"total_cents"`
	CreatedAt  time.Time `json:"created_at"`
	Customer   Customer  `json:"customer"`
}

// Filter is shared by both versions. Zero values mean "not filtered".
type Filter struct {
	Status string
	Email  string    // case-insensitive substring
	From   time.Time // first day, inclusive, UTC
	To     time.Time // last day, inclusive, UTC
}

// Open connects to PostgreSQL. lib/pq plans each query with its real
// parameter values, which matters here: "pending" is 3% of rows and
// "delivered" is 85%, so they can need different plans.
func Open(ctx context.Context, url string) (*sql.DB, error) {
	db, err := sql.Open("postgres", url)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(10)
	return db, db.PingContext(ctx)
}

type Querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}
