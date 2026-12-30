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
	cfg := parseFlags()
	if cfg.makeCert != "" {
		handleMakeCert(cfg.makeCert, cfg.certHost)
		return
	}
	validateFlags(cfg)
	token := os.Getenv("SOMNIWATT_TOKEN")
	validateToken(token, cfg.addr)

	co2 := setupCarbon(cfg.rate, cfg.country)
	jobs := setupSlurm(cfg.slurmMode)
	validateActions(cfg.actions, jobs, token)

	store, err := server.Open(cfg.dbPath, server.Options{
		IdleAfter: cfg.idleAfter, HourlyPrice: cfg.hourly, Currency: cfg.currency,
		WarmNodes: cfg.warm, SleepAfter: cfg.sleepAfter, WakeTime: cfg.wake,
		Carbon: co2, Slurm: jobs, AllowActions: cfg.actions,
	}, time.Now)
	if err != nil {
		log.Fatal(err)
	}

	if jobs != nil {
		go store.WatchJobs(context.Background())
	}
	runServer(cfg.addr, cfg.tlsCert, cfg.tlsKey, store, token)
}

type config struct {
	addr         string
	idleAfter    time.Duration
	hourly       float64
	currency     string
	dbPath       string
	tlsCert      string
	tlsKey       string
	makeCert     string
	certHost     string
	warm         int
	sleepAfter   time.Duration
	wake         time.Duration
	country      string
	rate         float64
	slurmMode    string
	actions      bool
}

func parseFlags() config {
	var cfg config
	flag.StringVar(&cfg.addr, "addr", "127.0.0.1:8090", "listen address")
	flag.DurationVar(&cfg.idleAfter, "idle-after", 10*time.Minute, "time under 5 % utilisation before a GPU is idle")
	flag.Float64Var(&cfg.hourly, "gpu-hourly-price", 2.5, "price of one GPU hour, for estimates")
	flag.StringVar(&cfg.currency, "currency", "USD", "currency of the price, a 3-letter code such as EUR or GBP; nothing is converted")
	flag.StringVar(&cfg.dbPath, "db", "somniwatt.db", "SQLite database file")
	flag.StringVar(&cfg.tlsCert, "tls-cert", "", "serve HTTPS with this certificate file")
	flag.StringVar(&cfg.tlsKey, "tls-key", "", "key file of -tls-cert")
	flag.StringVar(&cfg.makeCert, "make-cert", "", "write a self-signed server.crt and server.key into this folder and exit")
	flag.StringVar(&cfg.certHost, "cert-host", "", "extra name or address for -make-cert, besides those of this machine")
	flag.IntVar(&cfg.warm, "warm-nodes", 1, "idle nodes to keep ready for the next job")
	flag.DurationVar(&cfg.sleepAfter, "sleep-after", 30*time.Minute, "idle time before a node could be put to sleep")
	flag.DurationVar(&cfg.wake, "wake-time", 5*time.Minute, "time a node takes to wake, for estimates")
	flag.StringVar(&cfg.country, "country", "", "two-letter country code, for the CO2 estimate")
	flag.Float64Var(&cfg.rate, "carbon-g-per-kwh", 0, "grams of CO2 per kWh, instead of the average of -country")
	flag.StringVar(&cfg.slurmMode, "slurm", "off", "read running jobs from Slurm: off, on, or sim for a demo")
	flag.BoolVar(&cfg.actions, "allow-actions", false, "let a person approve putting idle nodes to sleep through Slurm")
	flag.Parse()
	return cfg
}

func handleMakeCert(dir, extraHost string) {
	hosts := tlscert.LocalHosts()
	if extraHost != "" {
		hosts = append(hosts, extraHost)
	}
	fingerprint, err := tlscert.Create(dir, hosts)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(fingerprint)
}

func validateFlags(cfg config) {
	if (cfg.tlsCert == "") != (cfg.tlsKey == "") {
		log.Fatal("-tls-cert and -tls-key go together")
	}
	if cfg.idleAfter < 0 || !(cfg.hourly >= 0) {
		log.Fatal("-idle-after and -gpu-hourly-price must not be negative")
	}
	if !regexp.MustCompile(`^[A-Z]{3}$`).MatchString(cfg.currency) {
		log.Fatal("-currency must be a 3-letter code such as USD, EUR or GBP")
	}
	if cfg.warm < 0 || cfg.sleepAfter < 0 || cfg.wake < 0 || !(cfg.rate >= 0 && cfg.rate <= 2000) {
		log.Fatal("-warm-nodes, -sleep-after, -wake-time and -carbon-g-per-kwh (at most 2000) must not be negative")
	}
}

func validateToken(token, addr string) {
	if token == "" && !loopback(addr) {
		log.Fatal("set SOMNIWATT_TOKEN to listen beyond this machine, or use -addr 127.0.0.1:8090")
	}
}

func setupCarbon(rate float64, country string) *api.Carbon {
	if rate > 0 {
		return &api.Carbon{GPerKWh: rate, Source: "set by the operator"}
	}
	if country != "" {
		r, ok := carbon.Lookup(country)
		if !ok {
			log.Fatalf("no CO2 average for country %q; use -carbon-g-per-kwh", country)
		}
		return &api.Carbon{GPerKWh: r.GPerKWh, Country: strings.ToUpper(country), Source: r.Source + ", via Our World in Data"}
	}
	return nil
}

func setupSlurm(mode string) slurm.Client {
	switch mode {
	case "off":
		return nil
	case "on":
		return slurm.New()
	case "sim":
		return slurm.NewSim()
	default:
		log.Fatal("-slurm must be off, on or sim")
		return nil
	}
}

func validateActions(actions bool, jobs slurm.Client, token string) {
	if actions && (jobs == nil || token == "") {
		log.Fatal("-allow-actions needs -slurm and SOMNIWATT_TOKEN")
	}
}

func runServer(addr, tlsCert, tlsKey string, store *server.Store, token string) {
	srv := &http.Server{
		Addr:              addr,
		Handler:           server.Handler(store, token),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       time.Minute,
	}
	log.Printf("somniwatt-server listening on %s (database %s, token required: %t, HTTPS: %t)",
		addr, store.Path(), token != "", tlsCert != "")
	if tlsCert != "" {
		log.Fatal(srv.ListenAndServeTLS(tlsCert, tlsKey))
	}
	if !loopback(addr) {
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
