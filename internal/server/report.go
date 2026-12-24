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
)

const (
	defaultReportDays = 14
	maxReportDays     = int(dataRetention / (24 * time.Hour))
)

//go:embed report.html
var reportHTML string

var reportTemplate = template.Must(template.New("report").Parse(reportHTML))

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
		Price:     strconv.FormatFloat(s.hourlyPrice, 'f', 2, 64),
		IdleAfter: s.idleAfter.String(),
		Currency:  s.currency,
		Total:     reportRow{hourlyPrice: s.hourlyPrice},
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
		g := reportRow{hourlyPrice: s.hourlyPrice}
		if err := rows.Scan(&g.Node, &g.Index, &g.Model, &g.observedS, &g.utilS, &g.idleS, &g.idleK); err != nil {
			return out, err
		}
		out.GPUs = append(out.GPUs, g)
		if len(out.Nodes) == 0 || out.Nodes[len(out.Nodes)-1].Node != g.Node {
			out.Nodes = append(out.Nodes, reportRow{Node: g.Node, hourlyPrice: s.hourlyPrice})
		}
		out.Nodes[len(out.Nodes)-1].add(g)
		out.Total.add(g)
	}
	out.NodeCount = len(out.Nodes)
	return out, rows.Err()
}

func (s *Store) serveReport(w http.ResponseWriter, r *http.Request) {
	days := defaultReportDays
	if q := r.URL.Query().Get("days"); q != "" {
		d, err := strconv.Atoi(q)
		if err != nil || d < 1 || d > maxReportDays {
			http.Error(w, "days must be between 1 and 30", http.StatusBadRequest)
			return
		}
		days = d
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
