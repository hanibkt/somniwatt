// Command somniwatt-agent reads GPUs and sends the readings to the server.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/hanibkt/somniwatt/internal/api"
	"github.com/hanibkt/somniwatt/internal/gpu"
	"github.com/hanibkt/somniwatt/internal/tlscert"
)

func main() {
	hostname, _ := os.Hostname()
	server := flag.String("server", "http://127.0.0.1:8090", "server URL")
	interval := flag.Duration("interval", 5*time.Second, "time between samples")
	node := flag.String("node", hostname, "name of this node")
	sim := flag.Bool("sim", false, "simulate GPUs")
	simNodes := flag.Int("sim-nodes", 3, "simulated nodes")
	simGPUs := flag.Int("sim-gpus", 4, "simulated GPUs per node")
	ca := flag.String("ca", "", "trust only this certificate file, for a server with a self-signed one")
	flag.Parse()
	if *interval <= 0 || *simNodes < 1 || *simGPUs < 1 {
		log.Fatal("-interval, -sim-nodes and -sim-gpus must be positive")
	}

	var reader gpu.Reader
	if *sim {
		reader = gpu.NewSim(*simNodes, *simGPUs)
	} else {
		r, err := gpu.NewNVML(*node)
		if err != nil {
			log.Fatal(err)
		}
		reader = r
	}
	defer reader.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	url := strings.TrimRight(*server, "/") + "/v1/samples"
	token := os.Getenv("SOMNIWATT_TOKEN")
	client := &http.Client{Timeout: 10 * time.Second}
	if *ca != "" {
		cfg, err := tlscert.Client(*ca)
		if err != nil {
			log.Fatal(err)
		}
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.TLSClientConfig = cfg
		client.Transport = transport
	}
	ticker := time.NewTicker(*interval)
	defer ticker.Stop()
	log.Printf("somniwatt-agent sending to %s every %s", *server, *interval)

	for {
		reports, err := reader.Read()
		if err != nil {
			log.Print(err)
		}
		for _, r := range reports {
			if err := send(ctx, client, url, token, r); err != nil && ctx.Err() == nil {
				log.Print(err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func send(ctx context.Context, client *http.Client, url, token string, r api.Report) error {
	body, err := json.Marshal(r)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 200))
		return fmt.Errorf("server answered %s: %s", res.Status, bytes.TrimSpace(msg))
	}
	_, _ = io.Copy(io.Discard, res.Body)
	return nil
}
