package main

import (
	"cmp"
	"context"
	"log"
	"net/http"
	"os"
	"time"

	"example.com/slow-query-fix/internal/orders"
)

func main() {
	db, err := orders.Open(context.Background(), os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	srv := &http.Server{
		Addr:              cmp.Or(os.Getenv("ADDR"), "localhost:8080"),
		Handler:           orders.Handler(db),
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("listening on %s", srv.Addr)
	log.Fatal(srv.ListenAndServe())
}
