package server

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"time"

	"github.com/hanibkt/somniwatt/internal/api"
	_ "modernc.org/sqlite" // the pure Go driver
)

const (
	dataRetention = 30 * 24 * time.Hour
	maxPoints     = 720 // most points one history answer holds, about
	pruneEvery    = time.Hour
)

// points is the fleet over time, one row per pointStep. usage (per GPU) and
// fleet are sums per hour, so their size does not depend on the agent interval.
// rests are the times a whole node had no work and no job, in unix seconds.
const schema = `
CREATE TABLE IF NOT EXISTS points (
	bucket INTEGER PRIMARY KEY, t INTEGER NOT NULL,
	util REAL NOT NULL, power REAL NOT NULL, idle INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS usage (
	hour INTEGER NOT NULL, node TEXT NOT NULL, gpu TEXT NOT NULL,
	idx INTEGER NOT NULL, name TEXT NOT NULL,
	observed_s REAL NOT NULL, util_s REAL NOT NULL, idle_s REAL NOT NULL, idle_kwh REAL NOT NULL,
	PRIMARY KEY (hour, node, gpu)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS fleet (
	hour INTEGER PRIMARY KEY,
	observed_s REAL NOT NULL, idle_s REAL NOT NULL, idle_kwh REAL NOT NULL);
CREATE TABLE IF NOT EXISTS rests (
	node TEXT NOT NULL, start INTEGER NOT NULL, end INTEGER NOT NULL,
	gpus INTEGER NOT NULL, kwh REAL NOT NULL, resumed INTEGER NOT NULL,
	PRIMARY KEY (node, start)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS teams (
	hour INTEGER NOT NULL, team TEXT NOT NULL,
	gpu_s REAL NOT NULL, idle_s REAL NOT NULL,
	PRIMARY KEY (hour, team)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS actions (
	t INTEGER NOT NULL, node TEXT NOT NULL, kind TEXT NOT NULL,
	state TEXT NOT NULL, error TEXT NOT NULL);
`

func openDB(path string) (*sql.DB, error) {
	// The history says who uses what: only this user may read it.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	f.Close()
	dsn := "file:" + (&url.URL{Path: path}).EscapedPath() +
		"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("database %s: %w", path, err)
	}
	return db, nil
}

// gpuUsage is what one GPU did during one interval between two samples.
type gpuUsage struct {
	gpu                            string
	index                          int
	name                           string
	seconds, utilS, idleS, idleKWh float64
	team                           string // empty without a Slurm job
}

// minRest is the shortest rest worth storing: no replayed policy sleeps sooner.
const minRest = 10 * time.Minute

// restSpan is a time during which no GPU of a node did any work.
type restSpan struct {
	start   time.Time
	gpus    int
	kWh     float64
	resumed bool
}

// save writes one report's effect in one transaction. fleetSeconds is the time
// that no earlier report has covered.
func (s *Store) save(now time.Time, node string, usage []gpuUsage, rest *restSpan, fleetSeconds float64, p api.Point) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	hour := now.Truncate(time.Hour).Unix()
	var idleS, idleKWh float64
	for _, u := range usage {
		idleS += u.idleS
		idleKWh += u.idleKWh
		if _, err := tx.Exec(`INSERT INTO usage VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT DO UPDATE SET idx = excluded.idx, name = excluded.name,
			observed_s = observed_s + excluded.observed_s, util_s = util_s + excluded.util_s,
			idle_s = idle_s + excluded.idle_s, idle_kwh = idle_kwh + excluded.idle_kwh`,
			hour, node, u.gpu, u.index, u.name, u.seconds, u.utilS, u.idleS, u.idleKWh); err != nil {
			return err
		}
	}
	for _, u := range usage {
		if u.team == "" {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO teams VALUES (?, ?, ?, ?)
			ON CONFLICT DO UPDATE SET gpu_s = gpu_s + excluded.gpu_s, idle_s = idle_s + excluded.idle_s`,
			hour, u.team, u.seconds, u.idleS); err != nil {
			return err
		}
	}
	if rest != nil && now.Sub(rest.start) >= minRest {
		if _, err := tx.Exec(`INSERT OR REPLACE INTO rests VALUES (?, ?, ?, ?, ?, ?)`,
			node, rest.start.Unix(), now.Unix(), rest.gpus, rest.kWh, rest.resumed); err != nil {
			return err
		}
	}
	if len(usage) > 0 {
		if _, err := tx.Exec(`INSERT INTO fleet VALUES (?, ?, ?, ?)
			ON CONFLICT DO UPDATE SET observed_s = observed_s + excluded.observed_s,
			idle_s = idle_s + excluded.idle_s, idle_kwh = idle_kwh + excluded.idle_kwh`,
			hour, fleetSeconds, idleS, idleKWh); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO points VALUES (?, ?, ?, ?, ?)`,
		p.Time.Truncate(pointStep).Unix(), p.Time.UnixNano(), p.AvgUtilPct, p.PowerW, p.IdleGPUs); err != nil {
		return err
	}
	return tx.Commit()
}

// oldestHour is the first hourly row still inside the retention time.
func oldestHour(now time.Time) int64 {
	return now.Add(-dataRetention).Truncate(time.Hour).Unix()
}

// pruneDB deletes rows older than the retention time, at most once an hour.
// SQLite reuses the freed pages, so the file stops growing.
func (s *Store) pruneDB(now time.Time) error {
	if now.Sub(s.pruned) < pruneEvery {
		return nil
	}
	for query, limit := range map[string]int64{
		`DELETE FROM points WHERE bucket < ?`: now.Add(-dataRetention).Unix(),
		`DELETE FROM usage WHERE hour < ?`:    oldestHour(now),
		`DELETE FROM fleet WHERE hour < ?`:    oldestHour(now),
		`DELETE FROM teams WHERE hour < ?`:    oldestHour(now),
		`DELETE FROM rests WHERE end < ?`:     oldestHour(now),
		`DELETE FROM actions WHERE t < ?`:     now.Add(-dataRetention).Unix(),
	} {
		if _, err := s.db.Exec(query, limit); err != nil {
			return err
		}
	}
	s.pruned = now
	return nil
}

// History returns the points of the last d, oldest first. Long periods are
// averaged into wider steps so the answer stays small.
func (s *Store) History(d time.Duration) (api.History, error) {
	d = min(d, dataRetention)
	since := s.now().Add(-d)
	step := pointStep * max(1, (d+pointStep*maxPoints-1)/(pointStep*maxPoints))
	h := api.History{Points: []api.Point{}}
	rows, err := s.db.Query(`SELECT max(t), avg(util), avg(power), CAST(round(avg(idle)) AS INTEGER)
		FROM points WHERE bucket >= ? AND t >= ? GROUP BY bucket / ? ORDER BY 1`,
		since.Truncate(pointStep).Unix(), since.UnixNano(), int64(step/time.Second))
	if err != nil {
		return h, err
	}
	defer rows.Close()
	for rows.Next() {
		var t int64
		var p api.Point
		if err := rows.Scan(&t, &p.AvgUtilPct, &p.PowerW, &p.IdleGPUs); err != nil {
			return h, err
		}
		p.Time = time.Unix(0, t).UTC()
		h.Points = append(h.Points, p)
	}
	return h, rows.Err()
}
