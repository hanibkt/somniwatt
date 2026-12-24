// Command somniwatt-server collects samples and serves advice. It changes nothing.
package main

import (
	"flag"
	"log"
	"net/http"
	"os"
	"regexp"
	"time"

	"github.com/hanibkt/somniwatt/internal/server"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8090", "listen address")
	idleAfter := flag.Duration("idle-after", 10*time.Minute, "time under 5 % utilisation before a GPU is idle")
	hourly := flag.Float64("gpu-hourly-price", 2.5, "price of one GPU hour, for estimates")
	currency := flag.String("currency", "USD", "currency of the price, a 3-letter code such as EUR or GBP; nothing is converted")
	dbPath := flag.String("db", "somniwatt.db", "SQLite database file")
	flag.Parse()
	if *idleAfter < 0 || !(*hourly >= 0) {
		log.Fatal("-idle-after and -gpu-hourly-price must not be negative")
	}

	if !regexp.MustCompile(`^[A-Z]{3}$`).MatchString(*currency) {
		log.Fatal("-currency must be a 3-letter code such as USD, EUR or GBP")
	}

	store, err := server.Open(*dbPath, *idleAfter, *hourly, *currency, time.Now)
	if err != nil {
		log.Fatal(err)
	}

	token := os.Getenv("SOMNIWATT_TOKEN")
	srv := &http.Server{
		Addr:              *addr,
		Handler:           server.Handler(store, token),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       time.Minute,
	}
	log.Printf("somniwatt-server listening on %s (database %s, token required: %t)", *addr, *dbPath, token != "")
	log.Fatal(srv.ListenAndServe())
}
