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
| Server `somniwatt-server` | Stores history, serves the dashboard and report, gives advice | `cmd/somniwatt-server`, `internal/server`, `internal/advisor` |
| Shared types | The data format both sides use | `internal/api` |
| Dashboard | One web page (Next.js static export), built into the server | `web/`, `internal/webui` |

## Install on Linux

Needs Linux x86_64 with systemd, and the NVIDIA driver where the agent runs.
No Docker, Node or Go.

The repository is private, so downloading needs access to it. Get
`somniwatt-VERSION-linux-amd64.tar.gz` from a release or from the `release`
workflow run on GitHub, copy it to the machine, then:

```sh
tar -xzf somniwatt-*.tar.gz && cd somniwatt-*/ && sudo ./install.sh
```

This installs the server and the agent as systemd services, keeps data in
`/var/lib/somniwatt` and generates a token. Read it with:

```sh
sudo cat /etc/somniwatt/token.env
```

Open `http://127.0.0.1:8090` and sign in with any user name and the token as
password. Set your own GPU price with `sudo ./install.sh --gpu-hourly-price 3.1 --currency EUR`.
Without `--currency` the installer guesses GBP, EUR or USD from the time zone (USD on UTC).
Amounts are never converted: give the price in that currency.
Running the installer again upgrades in place and keeps settings and token.

### Reaching the server from another machine

The server listens on localhost only and has no TLS. Do not expose it as it
is. Use an SSH tunnel, then open `http://127.0.0.1:8090` on your own computer:

```sh
ssh -L 8090:127.0.0.1:8090 user@gpu-server
```

Or put a TLS proxy in front of it.

### More GPU machines

On each one, unpack the tarball and install only the agent, pointing at the
server through your TLS proxy (or through a tunnel that stays open):

```sh
sudo ./install.sh --agent-only --server https://somniwatt.example.com
```

It asks for the server's token; `--token-file FILE` reads it from a file.

### Report

Use "Download report" on the dashboard, or on the server machine (curl asks
for the token):

```sh
curl -f -u somniwatt -o report.html 'http://127.0.0.1:8090/v1/report?days=14'
```

It is one printable HTML file covering up to 30 days.

### Uninstall

`sudo ./install.sh uninstall` removes the services and binaries and keeps data,
settings and token. Add `--purge` to delete those too.

## Demo with simulated GPUs

You do not need an NVIDIA GPU for the demo. You need Go and Node. Open three
terminals in the repository root:

1. Server: `make demo-server`
2. Agent: `make demo-agent`
3. Dashboard: `cd web && npm ci && npm run dev`

Then open the dashboard address that the dev server prints. You should see
live nodes, a history chart, and a list of advice.

## Build

- `make test` runs the Go checks.
- `make build` puts the server, with the dashboard inside, and the agent in
  `bin/`.
- `make package` makes the linux/amd64 tarball. It needs linux/amd64, or a
  cross compiler given as `CC`.
- The real GPU reader needs Linux and cgo. Other builds get a stub; the
  simulator works everywhere.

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
- Wasted money and idle energy cover what the server observed in the last
  30 days. They survive a restart; time when the server or a node was offline
  never counts.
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
- `-db` (default `somniwatt.db`)
- `-idle-after` (default `10m`)
- `-gpu-hourly-price` (default `2.5`, only an example)
- `-currency` (default `USD`): 3-letter code of that price

An installed server reads its settings from `/etc/somniwatt/server.env`; the
agent reads `/etc/somniwatt/agent.env`. After editing, run
`sudo systemctl restart somniwatt-server somniwatt-agent`.

`SOMNIWATT_TOKEN`: if set on the server, the agent must send it as
`Authorization: Bearer <token>`. The dashboard and the GET routes also accept
it as an HTTP Basic password, with any user name.

## Limits

- 0.1 changes nothing. It only shows advice.
- Data is kept for 30 days.
- No TLS, and the server listens on localhost only by default.
- Not included: user accounts, billing, ML forecasting, DCGM, and Kubernetes
  integration.
- The token is a simple shared secret, not full user login.
- All money and energy numbers are estimates.
