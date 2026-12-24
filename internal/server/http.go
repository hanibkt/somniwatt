package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/hanibkt/somniwatt/internal/api"
)

const (
	maxBodyBytes = 64 << 10
	maxGPUs      = 64
	maxName      = 253
)

// Handler serves the API. A non-empty token is required on every route.
func Handler(s *Store, token string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/samples", func(w http.ResponseWriter, r *http.Request) {
		report, err := decodeReport(http.MaxBytesReader(w, r.Body, maxBodyBytes))
		if err != nil {
			status := http.StatusBadRequest
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				status = http.StatusRequestEntityTooLarge
			}
			http.Error(w, err.Error(), status)
			return
		}
		if err := s.Add(report); err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /v1/overview", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, s.Overview())
	})
	mux.HandleFunc("GET /v1/history", func(w http.ResponseWriter, r *http.Request) {
		minutes := 60
		if q := r.URL.Query().Get("minutes"); q != "" {
			m, err := strconv.Atoi(q)
			if err != nil || m < 1 || m > int(retention/time.Minute) {
				http.Error(w, "minutes must be between 1 and 1440", http.StatusBadRequest)
				return
			}
			minutes = m
		}
		writeJSON(w, s.History(time.Duration(minutes)*time.Minute))
	})
	mux.HandleFunc("GET /v1/recommendations", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, s.Recommendations())
	})

	if token == "" {
		return mux
	}
	// Hashing first gives equal lengths, so the comparison time says nothing.
	want := sha256.Sum256([]byte("Bearer " + token))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := sha256.Sum256([]byte(r.Header.Get("Authorization")))
		if subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v) // the client went away
}

func decodeReport(body io.Reader) (api.Report, error) {
	var r api.Report
	dec := json.NewDecoder(body)
	if err := dec.Decode(&r); err != nil {
		return r, fmt.Errorf("bad report: %w", err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return r, errors.New("bad report: trailing data")
	}
	if r.Node == "" || len(r.Node) > maxName {
		return r, errors.New("bad report: node name")
	}
	if len(r.GPUs) == 0 || len(r.GPUs) > maxGPUs {
		return r, errors.New("bad report: number of GPUs")
	}
	seen := map[string]bool{}
	indexes := map[int]bool{}
	for _, g := range r.GPUs {
		switch {
		case g.Index < 0 || indexes[g.Index] || seen[key(g)]:
			return r, errors.New("bad report: GPU index or uuid")
		case len(g.UUID) > maxName || len(g.Name) > maxName:
			return r, errors.New("bad report: GPU text too long")
		case g.UtilPct < 0 || g.UtilPct > 100:
			return r, errors.New("bad report: utilPct")
		case g.MemUsedMiB > g.MemTotalMiB || g.MemTotalMiB > 1<<30:
			return r, errors.New("bad report: memory")
		case g.TempC < -100 || g.TempC > 250:
			return r, errors.New("bad report: tempC")
		case g.PowerW < 0 || g.PowerW > 1e5 || g.PowerLimitW < 0 || g.PowerLimitW > 1e5:
			return r, errors.New("bad report: power")
		}
		seen[key(g)], indexes[g.Index] = true, true
	}
	return r, nil
}
