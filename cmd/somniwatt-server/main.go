// Command somniwatt-server collects samples and serves advice. It changes nothing.
package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"regexp"
	"time"

	"github.com/hanibkt/somniwatt/internal/server"
	"github.com/hanibkt/somniwatt/internal/tlscert"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8090", "listen address")
	idleAfter := flag.Duration("idle-after", 10*time.Minute, "time under 5 % utilisation before a GPU is idle")
	hourly := flag.Float64("gpu-hourly-price", 2.5, "price of one GPU hour, for estimates")
	currency := flag.String("currency", "USD", "currency of the price, a 3-letter code such as EUR or GBP; nothing is converted")
	dbPath := flag.String("db", "somniwatt.db", "SQLite database file")
	tlsCert := flag.String("tls-cert", "", "serve HTTPS with this certificate file")
	tlsKey := flag.String("tls-key", "", "key file of -tls-cert")
	makeCert := flag.String("make-cert", "", "write a self-signed server.crt and server.key into this folder and exit")
	certHost := flag.String("cert-host", "", "extra name or address for -make-cert, besides those of this machine")
	flag.Parse()
	if *makeCert != "" {
		hosts := tlscert.LocalHosts()
		if *certHost != "" {
			hosts = append(hosts, *certHost)
		}
		fingerprint, err := tlscert.Create(*makeCert, hosts)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(fingerprint)
		return
	}
	if (*tlsCert == "") != (*tlsKey == "") {
		log.Fatal("-tls-cert and -tls-key go together")
	}
	if *idleAfter < 0 || !(*hourly >= 0) {
		log.Fatal("-idle-after and -gpu-hourly-price must not be negative")
	}

	if !regexp.MustCompile(`^[A-Z]{3}$`).MatchString(*currency) {
		log.Fatal("-currency must be a 3-letter code such as USD, EUR or GBP")
	}

	token := os.Getenv("SOMNIWATT_TOKEN")
	if token == "" && !loopback(*addr) {
		log.Fatal("set SOMNIWATT_TOKEN to listen beyond this machine, or use -addr 127.0.0.1:8090")
	}

	store, err := server.Open(*dbPath, *idleAfter, *hourly, *currency, time.Now)
	if err != nil {
		log.Fatal(err)
	}

	srv := &http.Server{
		Addr:              *addr,
		Handler:           server.Handler(store, token),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       time.Minute,
	}
	log.Printf("somniwatt-server listening on %s (database %s, token required: %t, HTTPS: %t)",
		*addr, *dbPath, token != "", *tlsCert != "")
	if *tlsCert != "" {
		log.Fatal(srv.ListenAndServeTLS(*tlsCert, *tlsKey))
	}
	if !loopback(*addr) {
		log.Print("warning: plain HTTP beyond this machine sends the token unencrypted; use -tls-cert")
	}
	log.Fatal(srv.ListenAndServe())
}

// loopback reports whether addr can be reached from this machine only.
func loopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && ip.IsLoopback()
}
