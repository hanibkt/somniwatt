package server

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/hanibkt/somniwatt/internal/api"
)

const (
	defaultReportDays = 14
	maxReportDays     = int(dataRetention / (24 * time.Hour))
)

//go:embed report.html
var reportHTML string

var reportTemplate = template.Must(template.New("report").Funcs(template.FuncMap{
	"n0":      func(v float64) string { return fmt.Sprintf("%.0f", v) },
	"n1":      func(v float64) string { return fmt.Sprintf("%.1f", v) },
	"n2":      func(v float64) string { return fmt.Sprintf("%.2f", v) },
	"minutes": func(sec int64) string { return fmt.Sprintf("%.0f", float64(sec)/60) },
}).Parse(reportHTML))

// reportRow sums the usage of one GPU, one node or the fleet.
type reportRow struct {
	Node, Model                    string
	Index, GPUs                    int
	observedS, utilS, idleS, idleK float64
	hourlyPrice                    float64
}

func (r *reportRow) add(o reportRow) {
	r.GPUs++
	r.observedS += o.observedS
	r.utilS += o.utilS
	r.idleS += o.idleS
	r.idleK += o.idleK
}

func (r reportRow) ObservedHours() string { return fmt.Sprintf("%.1f", r.observedS/3600) }
func (r reportRow) IdleHours() string     { return fmt.Sprintf("%.1f", r.idleS/3600) }
func (r reportRow) IdleCost() string      { return fmt.Sprintf("%.2f", r.idleS/3600*r.hourlyPrice) }
func (r reportRow) IdleKWh() string       { return fmt.Sprintf("%.2f", r.idleK) }
func (r reportRow) AvgUtil() string       { return percent(r.utilS/100, r.observedS) }
func (r reportRow) IdleShare() string     { return percent(r.idleS, r.observedS) }

func percent(part, whole float64) string {
	if whole <= 0 {
		return "0.0"
	}
	return fmt.Sprintf("%.1f", min(100, 100*part/whole))
}

type report struct {
	Days                            int
	From, To                        string
	PeriodHours, ObservedHours      string
	ObservedShare, Price, IdleAfter string
	Currency                        string
	Total                           reportRow
	NodeCount                       int
	Nodes, GPUs                     []reportRow
	Savings                         api.Savings
	Teams                           []api.TeamUsage
	Carbon                          *api.Carbon // IdleKg covers this period
	Flex                            api.Flex
	Actions                         bool
}

// report sums the last days days, starting at a full hour.
func (s *Store) report(days int) (report, error) {
	now := s.now().UTC()
	from := now.Add(-time.Duration(days) * 24 * time.Hour).Truncate(time.Hour)
	since := max(from.Unix(), oldestHour(now))
	const layout = "2 January 2006 15:04 UTC"
	out := report{
		Days:      days,
		From:      from.Format(layout),
		To:        now.Format(layout),
		Price:     strconv.FormatFloat(s.HourlyPrice, 'f', 2, 64),
		IdleAfter: s.IdleAfter.String(),
		Currency:  s.Currency,
		Total:     reportRow{hourlyPrice: s.HourlyPrice},
	}

	var observed float64
	if err := s.db.QueryRow(`SELECT total(observed_s) FROM fleet WHERE hour >= ?`, since).Scan(&observed); err != nil {
		return out, err
	}
	period := now.Sub(from).Seconds()
	out.PeriodHours = fmt.Sprintf("%.1f", period/3600)
	out.ObservedHours = fmt.Sprintf("%.1f", observed/3600)
	out.ObservedShare = percent(observed, period)

	rows, err := s.db.Query(`SELECT node, max(idx), max(name),
		total(observed_s), total(util_s), total(idle_s), total(idle_kwh)
		FROM usage WHERE hour >= ? GROUP BY node, gpu ORDER BY node, max(idx), gpu`, since)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		g := reportRow{hourlyPrice: s.HourlyPrice}
		if err := rows.Scan(&g.Node, &g.Index, &g.Model, &g.observedS, &g.utilS, &g.idleS, &g.idleK); err != nil {
			return out, err
		}
		out.GPUs = append(out.GPUs, g)
		if len(out.Nodes) == 0 || out.Nodes[len(out.Nodes)-1].Node != g.Node {
			out.Nodes = append(out.Nodes, reportRow{Node: g.Node, hourlyPrice: s.HourlyPrice})
		}
		out.Nodes[len(out.Nodes)-1].add(g)
		out.Total.add(g)
	}
	out.NodeCount = len(out.Nodes)
	if err := rows.Err(); err != nil {
		return out, err
	}
	rows.Close() // the database has one connection

	if out.Savings, err = s.Savings(days); err != nil {
		return out, err
	}
	teams, err := s.Teams(days)
	if err != nil {
		return out, err
	}
	out.Teams, out.Actions = teams.Items, s.AllowActions
	if s.Carbon != nil {
		c := *s.Carbon
		c.IdleKg = out.Total.idleK * c.GPerKWh / 1000
		out.Carbon = &c
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out.Flex.TypicalW, out.Flex.Hours, err = s.flex(now)
	return out, err
}

// daysParam reads ?days=, or answers 400.
func daysParam(w http.ResponseWriter, r *http.Request) (int, bool) {
	q := r.URL.Query().Get("days")
	if q == "" {
		return defaultReportDays, true
	}
	d, err := strconv.Atoi(q)
	if err != nil || d < 1 || d > maxReportDays {
		http.Error(w, "days must be between 1 and 30", http.StatusBadRequest)
		return 0, false
	}
	return d, true
}

func (s *Store) serveReport(w http.ResponseWriter, r *http.Request) {
	days, ok := daysParam(w, r)
	if !ok {
		return
	}
	var page bytes.Buffer
	data, err := s.report(days)
	if err == nil {
		err = reportTemplate.Execute(&page, data)
	}
	if err != nil {
		log.Printf("report: %v", err)
		http.Error(w, "cannot build the report", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="somniwatt-report-%s.html"`, s.now().UTC().Format("2006-01-02")))
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write(page.Bytes()) // the client went away
}
