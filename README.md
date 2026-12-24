# SomniWatt

See what your idle GPUs cost. Version 0.1 is in development.

SomniWatt is for teams that rent or own NVIDIA GPUs. It shows how much money
and energy idle GPUs waste, and what you could do about it.

## What 0.1 does

- It only advises. It reads GPU metrics and says what it would do.
- It never changes a machine. It does not power off, limit, or sleep GPUs,
  and it does not move jobs.
- Acting on machines is left for later. A mistake could kill a customer's job.

## Parts

| Part | What it is | Folder |
|---|---|---|
| Agent `somniwatt-agent` | Reads GPU metrics with NVML, or a simulator | `cmd/somniwatt-agent`, `internal/gpu` |
| Server `somniwatt-server` | Keeps recent history in memory and gives advice | `cmd/somniwatt-server`, `internal/server`, `internal/advisor` |
| Shared types | The data format both sides use | `internal/api` |
| Dashboard | One web page (Next.js and TypeScript) | `web/` |

## Demo with simulated GPUs

You do not need an NVIDIA GPU for the demo. Open three terminals in the
repository root:

1. Server: `go run ./cmd/somniwatt-server -idle-after 30s`
2. Agent: `go run ./cmd/somniwatt-agent -sim`
3. Dashboard: `cd web && npm install && npm run dev`

Then open the dashboard address that the dev server prints. You should see
live nodes, a history chart, and a list of advice.

## Run on a Linux NVIDIA machine

- The real GPU reader needs Linux and cgo (`CGO_ENABLED=1`). It uses NVML,
  so the NVIDIA driver must be installed.
- Other builds get a stub. The simulator works everywhere.
- Start the server, then the agent without `-sim`:
  `go run ./cmd/somniwatt-agent -server http://127.0.0.1:8090`
- Start the dashboard as above. If the server runs on another machine, set
  `SOMNIWATT_API_URL` for the dashboard.

## How the advice works

- A GPU is **idle** when utilisation stays below 5 % for `idle-after`.
  Before that it is `busy` or `cooling`.
- `power_cap`: an idle GPU on a node that has busy GPUs. Usually it can only
  be limited, not powered off.
- `node_sleep`: every GPU on a node is idle. The last awake node is never
  suggested for sleep.
- `place_here`: where a new job could go. Running jobs are never moved.
- `keep_awake`: fleet use rose by 15 points or more in 5 minutes. Nothing is
  slept, and a spare is woken.
- A node with no sample for 30 s is `offline` and gets no advice.

## Money and energy

- Idle cost per hour = number of idle GPUs x price per GPU hour.
- Wasted money and idle energy add up only over what the server has seen since
  it started, up to 24 hours. The dashboard says so.
- All prices and savings are estimates. Money is saved only if the idle machine
  is really released or switched off.

## Settings

Agent flags:

- `-server` (default `http://127.0.0.1:8090`)
- `-interval` (default `5s`)
- `-node` (default: the hostname)
- `-sim`, `-sim-nodes` (default 3), `-sim-gpus` (default 4)

Server flags:

- `-addr` (default `127.0.0.1:8090`)
- `-idle-after` (default `10m`)
- `-gpu-hourly-usd` (default `2.5`)

Environment variables:

- `SOMNIWATT_TOKEN`: if set on the server, the agent and the API calls need
  `Authorization: Bearer <token>`. The dashboard uses it on its server side,
  so the token never reaches the browser.
- `SOMNIWATT_API_URL` (dashboard, default `http://127.0.0.1:8090`)

## Limits

- 0.1 changes nothing. It only shows advice.
- History is kept in memory for at most 24 hours. A server restart clears it.
- Not included: user accounts, billing, a database, ML forecasting, DCGM,
  and Kubernetes integration.
- The token is a simple shared secret, not full user login.
- All money and energy numbers are estimates.
