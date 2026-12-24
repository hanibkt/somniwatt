package server

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/hanibkt/somniwatt/internal/api"
	"github.com/hanibkt/somniwatt/internal/webui"
)

const (
	maxBodyBytes = 64 << 10
	maxGPUs      = 64
	maxName      = 253
)

// Handler serves the API and the dashboard. With a non-empty token, reading
// needs it as a Basic password or Bearer token, and sending samples as a Bearer
// token. Actions take the password too, but only from the dashboard itself.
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
			log.Printf("sample not stored: %v", err)
			msg := "cannot store the sample"
			if errors.Is(err, errTooManyNodes) {
				msg = err.Error()
			}
			http.Error(w, msg, http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /v1/overview", func(w http.ResponseWriter, _ *http.Request) {
		o, err := s.Overview()
		reply(w, o, err)
	})
	mux.HandleFunc("GET /v1/history", func(w http.ResponseWriter, r *http.Request) {
		minutes := 60
		if q := r.URL.Query().Get("minutes"); q != "" {
			m, err := strconv.Atoi(q)
			if err != nil || m < 1 || m > int(dataRetention/time.Minute) {
				http.Error(w, "minutes must be between 1 and 43200", http.StatusBadRequest)
				return
			}
			minutes = m
		}
		h, err := s.History(time.Duration(minutes) * time.Minute)
		reply(w, h, err)
	})
	mux.HandleFunc("GET /v1/recommendations", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, s.Recommendations())
	})
	mux.HandleFunc("GET /v1/savings", func(w http.ResponseWriter, r *http.Request) {
		days, ok := daysParam(w, r)
		if !ok {
			return
		}
		v, err := s.Savings(days)
		reply(w, v, err)
	})
	mux.HandleFunc("GET /v1/teams", func(w http.ResponseWriter, _ *http.Request) {
		v, err := s.Teams(maxReportDays)
		reply(w, v, err)
	})
	mux.HandleFunc("GET /v1/actions", func(w http.ResponseWriter, _ *http.Request) {
		v, err := s.Actions()
		reply(w, v, err)
	})
	mux.HandleFunc("POST /v1/actions", func(w http.ResponseWriter, r *http.Request) {
		if !fromDashboard(r) {
			http.Error(w, "actions must come from the dashboard", http.StatusForbidden)
			return
		}
		var req api.ActionRequest
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10))
		if dec.Decode(&req) != nil || dec.Decode(&struct{}{}) != io.EOF {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		a, err := s.Act(context.WithoutCancel(r.Context()), req)
		if isRefused(err) {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		reply(w, a, err)
	})
	mux.HandleFunc("GET /v1/report", s.serveReport)
	mux.Handle("GET /", webui.Handler())

	if token == "" {
		return mux
	}
	return requireToken(token, mux)
}

// fromDashboard reports whether an action was sent by our own page. Another
// site can make a browser send the stored password, but not this header.
func fromDashboard(r *http.Request) bool {
	site := r.Header.Get("Sec-Fetch-Site")
	return r.Header.Get("X-SomniWatt-Action") == "1" && (site == "" || site == "same-origin")
}

func requireToken(token string, next http.Handler) http.Handler {
	// Hashing first gives equal lengths, so the comparison time says nothing.
	want := sha256.Sum256([]byte(token))
	equal := func(got string) bool {
		sum := sha256.Sum256([]byte(got))
		return subtle.ConstantTimeCompare(sum[:], want[:]) == 1
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bearer, isBearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		ok := isBearer && equal(bearer)
		if reading := r.Method == http.MethodGet || r.Method == http.MethodHead; reading ||
			r.URL.Path == "/v1/actions" && fromDashboard(r) {
			if _, password, isBasic := r.BasicAuth(); isBasic {
				ok = equal(password)
			}
			if !ok {
				w.Header().Set("WWW-Authenticate", `Basic realm="SomniWatt", charset="UTF-8"`)
			}
		}
		if !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// reply answers with v, or logs err and answers 500.
func reply(w http.ResponseWriter, v any, err error) {
	if err != nil {
		log.Printf("database: %v", err)
		http.Error(w, "database error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, v)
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
