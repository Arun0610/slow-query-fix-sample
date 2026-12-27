package orders

import (
	"context"
	"fmt"
	"strings"
	"time"
)

type PageV1 struct {
	Orders []Order `json:"orders"`
	Page   int     `json:"page"`
	Total  int64   `json:"total"`
}

// whereV1 has the filters as they often get written the first time.
func whereV1(f Filter) (string, []any) {
	conds, args := []string{"true"}, []any{}
	add := func(cond string, v any) {
		args = append(args, v)
		conds = append(conds, fmt.Sprintf(cond, len(args)))
	}
	if f.Status != "" {
		add("status = $%d", f.Status)
	}
	if f.Email != "" {
		// Problem: LIKE '%term%' on lower(email) scans every customer.
		add("customer_id IN (SELECT id FROM customers WHERE lower(email) LIKE $%d)",
			"%"+escapeLike(strings.ToLower(f.Email))+"%")
	}
	// Problem: converting the column means an index on created_at can't be used.
	if !f.From.IsZero() {
		add("(created_at AT TIME ZONE 'UTC')::date >= $%d", f.From)
	}
	if !f.To.IsZero() {
		add("(created_at AT TIME ZONE 'UTC')::date <= $%d", f.To)
	}
	return strings.Join(conds, " AND "), args
}

func CountSQLV1(f Filter) (string, []any) {
	where, args := whereV1(f)
	return "SELECT count(*) FROM orders WHERE " + where, args
}

func ListSQLV1(f Filter, page int) (string, []any) {
	where, args := whereV1(f)
	// Problems: SELECT * reads columns nobody uses, and OFFSET makes
	// PostgreSQL produce and throw away every earlier row.
	return fmt.Sprintf("SELECT * FROM orders WHERE %s ORDER BY created_at DESC, id DESC LIMIT %d OFFSET %d",
		where, PageSize, (page-1)*PageSize), args
}

// ListV1 is the slow version.
func ListV1(ctx context.Context, db Querier, f Filter, page int) (PageV1, error) {
	if page < 1 {
		return PageV1{}, fmt.Errorf("%w: page must be 1 or more", ErrBadRequest)
	}
	out := PageV1{Page: page, Orders: []Order{}}

	// Problem: an exact count of every match, on every request.
	sql, args := CountSQLV1(f)
	if err := db.QueryRowContext(ctx, sql, args...).Scan(&out.Total); err != nil {
		return out, err
	}

	sql, args = ListSQLV1(f, page)
	rows, err := db.QueryContext(ctx, sql, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var o Order
		var note string
		if err := rows.Scan(&o.ID, &o.Customer.ID, &o.Status, &o.TotalCents, &note, &o.CreatedAt); err != nil {
			return out, err
		}
		o.CreatedAt = o.CreatedAt.UTC()
		out.Orders = append(out.Orders, o)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}

	// Problem: N+1. One extra round trip for each order on the page.
	for i := range out.Orders {
		c := &out.Orders[i].Customer
		var country string
		var created time.Time
		err := db.QueryRowContext(ctx, "SELECT * FROM customers WHERE id = $1", c.ID).
			Scan(&c.ID, &c.Name, &c.Email, &country, &created)
		if err != nil {
			return out, err
		}
	}
	return out, nil
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
