# SomniWatt 0.1 (MVP) — design

## Why
Show teams that rent or own NVIDIA GPUs how much money and energy idle GPUs waste,
and what they could do about it. The MVP must be enough to demo the project to a
first design partner. Nice-to-haves are out.

## Decision: observe and advise (dry run)
SomniWatt 0.1 never changes anything on a machine. It reads metrics and says what it
would do. Rejected for now: acting on GPUs or nodes (a mistake kills a customer's job);
Kubernetes-only operator (longer to build).

## Out of scope
Powering off or capping GPUs, moving running jobs, Kubernetes integration, user accounts,
billing, a database, ML forecasting, DCGM.

## Parts
| Part | Tech | Folder |
|---|---|---|
| Agent `somniwatt-agent` | Go + NVML (`github.com/NVIDIA/go-nvml`), plus a simulator | `cmd/somniwatt-agent`, `internal/gpu` |
| Server `somniwatt-server` | Go standard library, in-memory history | `cmd/somniwatt-server`, `internal/server`, `internal/advisor` |
| Shared types | Go | `internal/api` (already written, the contract) |
| Dashboard | Next.js (App Router) + TypeScript | `web/` |

Go module: `github.com/hanibkt/somniwatt`. Rust is not used: the agent spends its time
waiting and calling NVML, so the gain would be negligible.

NVML needs Linux and cgo. The NVML reader is behind `//go:build linux && cgo`; other
builds get a stub that says so. The simulator works everywhere.

## Rules of the advisor
- A GPU is **idle** when utilisation stays below 5 % for `idle-after` (default 10 min).
  State before that: `busy` (>= 5 %) or `cooling` (below 5 %, not long enough).
- `power_cap`: an idle GPU on a node that has other busy GPUs. A single GPU usually
  cannot be powered off, only limited.
- `node_sleep`: every GPU of a node is idle. Never suggest sleeping the last awake node
  (one node stays ready, because waking takes minutes).
- `place_here`: for new jobs, the already busy GPU with the most free memory and
  utilisation below 80 %. Running jobs are never moved.
- `keep_awake`: average utilisation of the fleet rose by 15 points or more over the last
  5 minutes; do not sleep anything, wake a spare. While it applies, no `node_sleep`.
- A node with no sample for 30 s is `offline` and gets no advice.

## Money and energy
- `idleCostPerHour` = number of idle GPUs x price per GPU hour (`-gpu-hourly-price`, default 2.5).
- `wastedCost` and `idleKWh` accumulate only over what the server has observed since it
  started (at most 24 h). The dashboard says so. This money is only saved if the machine
  is actually released or switched off.
- Every price and saving is shown as an estimate.

## HTTP API (server, default `127.0.0.1:8090`)
Types are in `internal/api/api.go`.
- `POST /v1/samples` body `api.Report` -> 204. If `SOMNIWATT_TOKEN` is set, needs
  `Authorization: Bearer <token>`.
- `GET /v1/overview` -> `api.Overview`
- `GET /v1/history?minutes=60` -> `api.History`
- `GET /v1/recommendations` -> `api.Recommendations`

Same token rule on the GET routes. The dashboard calls the server from its own
server side, so the token never reaches the browser.

## Flags
- agent: `-server` (http://127.0.0.1:8090), `-interval` (5s), `-node` (hostname),
  `-sim`, `-sim-nodes` (3), `-sim-gpus` (4)
- server: `-addr`, `-idle-after` (10m), `-gpu-hourly-price` (2.5), `-currency` (USD)
- dashboard env: `SOMNIWATT_API_URL` (default http://127.0.0.1:8090), `SOMNIWATT_TOKEN`

## Dashboard (one page)
Apple design principles, minimal, no generic "AI" look (no purple gradients, no glassy
card grid, no emoji). Light and dark. Shows: money wasted (the one big number), idle
cost per hour, GPUs busy/idle, power; a utilisation and power history chart; nodes with
their GPUs (utilisation, memory, temperature, power, state); the advice list with
reasons; clear loading, empty and "server unreachable" states.

## Done when
`go test ./...` and `go vet ./...` pass; `npm run build` passes in `web/`; with server,
simulated agent and dashboard running, the page shows live nodes, a chart and advice.

## Added to 0.1: what a 14-day audit needs
Replaces the lines above about in-memory history, "since it started (at most 24 h)" and the
Node-hosted dashboard.

- **No Docker.** One static server binary that also serves the dashboard, plus the agent binary.
  A client needs neither Node nor Go nor Docker.
- **Database:** SQLite through `modernc.org/sqlite` (pure Go). Flag `-db` (default
  `somniwatt.db`). Data kept 30 days; history and the money/energy totals survive a restart.
  Totals cover what was observed in those 30 days; gaps (server or node offline) never count.
- **Report:** `GET /v1/report?days=14` (1 to 30) returns a self-contained, printable HTML file
  (`Content-Disposition: attachment`): period covered and share of it actually observed, GPU
  and node counts, average utilisation, idle GPU hours, idle cost and energy (estimates, with
  the price per GPU hour), a table per node and per GPU, and the method and its limits.
  No claim of a saving that needs the machine to stay on.
- **Dashboard:** Next.js static export (`web/out`), copied into `internal/webui/dist` and
  embedded in the server. The browser calls `/v1/*` on the same origin. A "Download report"
  link points to `/v1/report?days=14`.
- **Token:** when `SOMNIWATT_TOKEN` is set, the dashboard and GET routes accept HTTP Basic
  auth (any user name, the token as password) or the Bearer token; POST accepts Bearer only.
- **Install:** a GitHub Actions workflow builds a `linux/amd64` tarball (both binaries and
  `install.sh`). `sudo ./install.sh` sets up systemd services; `sudo ./install.sh uninstall`
  removes them. `make build` builds everything locally.
- **Currency:** one per server (`-currency`, ISO 4217). The installer guesses GBP, EUR or USD
  from the time zone. Nothing is converted; the price is given in that currency. The database
  stores hours, not money, so changing price or currency restates the whole history.
- **Remote access:** localhost only by default, reached through an SSH tunnel. `install.sh --https`
  listens on port 8443 with a self-signed certificate; agents pin a copy of it (`-ca`). The server
  refuses to listen beyond localhost without a token.

## Added to 0.1: proof before action
What sets SomniWatt apart: it shows, on the customer's own past data, what sleeping idle nodes
would have freed and which work would have waited, before anything is touched. This replaces the
lines above that rule out jobs, actions and a rise-only view. Types are in `internal/api/api.go`.

- **Jobs** (`internal/slurm`): with `-slurm`, the server reads running jobs from Slurm and links each
  GPU to a job and a team (the Slurm account). Kept: job id, team, start, GPUs. Never kept: user
  names, job names, commands, scripts, paths. If a site names its accounts after people, the team
  is a person: use group accounts there. Nothing inside a job, a file or GPU memory is read.
- **Replay** (`internal/replay`): three policies on the real idle spans of whole nodes. Cautious:
  sleep after 60 min, 2 nodes warm. Balanced: 30 min, 1 warm. Maximum: 10 min, 0 warm.
- **Levels** (`internal/levels`): active, warm (kept ready), light (on, no model loaded), deep (could
  be off). When load rises fast, every idle node is warm.
- **Actions**: off unless `-allow-actions`, which needs `-slurm` and a token. A person approves each
  one. Only a node at level deep, with no job, can be put to sleep, and only through Slurm's own
  power saving, which never stops a running job. SomniWatt never cancels a job.
- **Carbon** (`internal/carbon`): idle kWh x the yearly average rate of `-country`, or `-carbon-g-per-kwh`.
- **Flexibility**: GPU power of nodes at level deep, now and in 9 of 10 observed hours. Selling it to a
  grid operator is a contract the customer makes; SomniWatt only measures it.
- **Not included**: acting without approval, Kubernetes, reading live grid signals.
