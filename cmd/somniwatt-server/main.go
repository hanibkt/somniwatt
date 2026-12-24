// Command somniwatt-server collects samples and serves advice. It changes nothing unless
// -allow-actions is set and a person approves.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/hanibkt/somniwatt/internal/api"
	"github.com/hanibkt/somniwatt/internal/carbon"
	"github.com/hanibkt/somniwatt/internal/server"
	"github.com/hanibkt/somniwatt/internal/slurm"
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
	warm := flag.Int("warm-nodes", 1, "idle nodes to keep ready for the next job")
	sleepAfter := flag.Duration("sleep-after", 30*time.Minute, "idle time before a node could be put to sleep")
	wake := flag.Duration("wake-time", 5*time.Minute, "time a node takes to wake, for estimates")
	country := flag.String("country", "", "two-letter country code, for the CO2 estimate")
	rate := flag.Float64("carbon-g-per-kwh", 0, "grams of CO2 per kWh, instead of the average of -country")
	slurmMode := flag.String("slurm", "off", "read running jobs from Slurm: off, on, or sim for a demo")
	actions := flag.Bool("allow-actions", false, "let a person approve putting idle nodes to sleep through Slurm")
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

	if *warm < 0 || *sleepAfter < 0 || *wake < 0 || !(*rate >= 0 && *rate <= 2000) {
		log.Fatal("-warm-nodes, -sleep-after, -wake-time and -carbon-g-per-kwh (at most 2000) must not be negative")
	}
	var co2 *api.Carbon
	if *rate > 0 {
		co2 = &api.Carbon{GPerKWh: *rate, Source: "set by the operator"}
	} else if *country != "" {
		r, ok := carbon.Lookup(*country)
		if !ok {
			log.Fatalf("no CO2 average for country %q; use -carbon-g-per-kwh", *country)
		}
		co2 = &api.Carbon{GPerKWh: r.GPerKWh, Country: strings.ToUpper(*country), Source: r.Source + ", via Our World in Data"}
	}
	var jobs slurm.Client
	switch *slurmMode {
	case "off":
	case "on":
		jobs = slurm.New()
	case "sim":
		jobs = slurm.NewSim()
	default:
		log.Fatal("-slurm must be off, on or sim")
	}
	if *actions && (jobs == nil || token == "") {
		log.Fatal("-allow-actions needs -slurm and SOMNIWATT_TOKEN")
	}

	store, err := server.Open(*dbPath, server.Options{
		IdleAfter: *idleAfter, HourlyPrice: *hourly, Currency: *currency,
		WarmNodes: *warm, SleepAfter: *sleepAfter, WakeTime: *wake,
		Carbon: co2, Slurm: jobs, AllowActions: *actions,
	}, time.Now)
	if err != nil {
		log.Fatal(err)
	}

	if jobs != nil {
		go store.WatchJobs(context.Background())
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
