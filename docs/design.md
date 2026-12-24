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
- `idleCostPerHourUSD` = number of idle GPUs x price per GPU hour (`-gpu-hourly-usd`, default 2.5).
- `wastedUSD` and `idleKWh` accumulate only over what the server has observed since it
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
- server: `-addr`, `-idle-after` (10m), `-gpu-hourly-usd` (2.5)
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
