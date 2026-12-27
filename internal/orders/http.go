package orders

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"
)

var statuses = []string{"pending", "processing", "shipped", "delivered", "cancelled"}

func parseFilter(q url.Values) (f Filter, err error) {
	f.Status, f.Email = q.Get("status"), q.Get("email")
	if f.Status != "" && !slices.Contains(statuses, f.Status) {
		return f, fmt.Errorf("%w: unknown status", ErrBadRequest)
	}
	for name, dst := range map[string]*time.Time{"from": &f.From, "to": &f.To} {
		if v := q.Get(name); v != "" {
			if *dst, err = time.Parse(time.DateOnly, v); err != nil {
				return f, fmt.Errorf("%w: %s must look like 2026-01-31", ErrBadRequest, name)
			}
		}
	}
	return f, nil
}

// Handler serves GET /v1/orders (slow) and GET /v2/orders (fixed).
func Handler(db Querier) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/orders", func(w http.ResponseWriter, r *http.Request) {
		f, err := parseFilter(r.URL.Query())
		page := 1
		if v := r.URL.Query().Get("page"); v != "" && err == nil {
			if page, err = strconv.Atoi(v); err != nil {
				err = fmt.Errorf("%w: page must be a number", ErrBadRequest)
			}
		}
		if err != nil {
			respond(w, nil, err)
			return
		}
		out, err := ListV1(r.Context(), db, f, page)
		respond(w, out, err)
	})
	mux.HandleFunc("GET /v2/orders", func(w http.ResponseWriter, r *http.Request) {
		f, err := parseFilter(r.URL.Query())
		if err != nil {
			respond(w, nil, err)
			return
		}
		cur, err := DecodeCursor(r.URL.Query().Get("cursor"))
		if err != nil {
			respond(w, nil, err)
			return
		}
		out, err := ListV2(r.Context(), db, f, cur)
		respond(w, out, err)
	})
	return mux
}

func respond(w http.ResponseWriter, body any, err error) {
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		code, msg := http.StatusInternalServerError, "internal error"
		if errors.Is(err, ErrBadRequest) {
			code, msg = http.StatusBadRequest, err.Error()
		} else {
			log.Print(err)
		}
		w.WriteHeader(code)
		body = map[string]string{"error": msg}
	}
	_ = json.NewEncoder(w).Encode(body)
}
