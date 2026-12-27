package orders

import (
	"context"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type PageV2 struct {
	Orders     []Order `json:"orders"`
	NextCursor string  `json:"next_cursor,omitempty"` // empty on the last page
}

// Cursor marks the last row of a page. The id breaks ties between orders
// placed in the same second, so no row is skipped or repeated.
type Cursor struct {
	CreatedAt time.Time
	ID        int64
}

func (c Cursor) Encode() string {
	return base64.RawURLEncoding.EncodeToString(
		fmt.Appendf(nil, "%d.%d", c.CreatedAt.UnixMicro(), c.ID))
}

func DecodeCursor(s string) (*Cursor, error) {
	if s == "" {
		return nil, nil
	}
	bad := fmt.Errorf("%w: invalid cursor", ErrBadRequest)
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, bad
	}
	a, b, ok := strings.Cut(string(raw), ".")
	micros, err1 := strconv.ParseInt(a, 10, 64)
	id, err2 := strconv.ParseInt(b, 10, 64)
	if !ok || err1 != nil || err2 != nil {
		return nil, bad
	}
	t := time.UnixMicro(micros).UTC()
	if t.Year() < 1970 || t.Year() > 9999 {
		return nil, bad
	}
	return &Cursor{t, id}, nil
}

func ListSQLV2(f Filter, after *Cursor) (string, []any) {
	conds, args := []string{"true"}, []any{}
	add := func(cond string, v any) {
		args = append(args, v)
		conds = append(conds, fmt.Sprintf(cond, len(args)))
	}
	if f.Status != "" {
		add("o.status = $%d", f.Status)
	}
	if f.Email != "" {
		// ILIKE on the plain column can use the trigram index.
		add("c.email ILIKE $%d", "%"+escapeLike(f.Email)+"%")
	}
	// Half-open range on the bare column, so the index can seek to it.
	if !f.From.IsZero() {
		add("o.created_at >= $%d", f.From)
	}
	if !f.To.IsZero() {
		add("o.created_at < $%d", f.To.AddDate(0, 0, 1))
	}
	if after != nil {
		// Keyset pagination: start right after the last row the caller saw.
		args = append(args, after.CreatedAt, after.ID)
		conds = append(conds, fmt.Sprintf("(o.created_at, o.id) < ($%d, $%d)", len(args)-1, len(args)))
	}
	// The join replaces the N+1 lookups. One extra row says if there is a next page.
	return fmt.Sprintf(`SELECT o.id, o.status, o.total_cents, o.created_at, c.id, c.name, c.email
FROM orders o JOIN customers c ON c.id = o.customer_id
WHERE %s
ORDER BY o.created_at DESC, o.id DESC
LIMIT %d`, strings.Join(conds, " AND "), PageSize+1), args
}

// ListV2 is the fixed version.
func ListV2(ctx context.Context, db Querier, f Filter, after *Cursor) (PageV2, error) {
	out := PageV2{Orders: []Order{}}
	if f.Email != "" && utf8.RuneCountInString(f.Email) < 3 {
		// Shorter terms hold no trigram, so the index can't help.
		return out, fmt.Errorf("%w: email search needs at least 3 characters", ErrBadRequest)
	}
	sql, args := ListSQLV2(f, after)
	rows, err := db.QueryContext(ctx, sql, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var o Order
		if err := rows.Scan(&o.ID, &o.Status, &o.TotalCents, &o.CreatedAt,
			&o.Customer.ID, &o.Customer.Name, &o.Customer.Email); err != nil {
			return out, err
		}
		o.CreatedAt = o.CreatedAt.UTC()
		out.Orders = append(out.Orders, o)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if len(out.Orders) > PageSize {
		out.Orders = out.Orders[:PageSize]
		last := out.Orders[PageSize-1]
		out.NextCursor = Cursor{last.CreatedAt, last.ID}.Encode()
	}
	return out, nil
}
