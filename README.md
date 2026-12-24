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

### Machines without a screen

By default the server listens on localhost only. Two ways to open the dashboard
from your own computer:

**SSH**, nothing to change on the server. Keep this running, then open
`http://127.0.0.1:8090`:

```sh
ssh -N -L 8090:127.0.0.1:8090 user@gpu-server
```

**HTTPS**, for a team:

```sh
sudo ./install.sh --https
```

The dashboard is then at `https://SERVER:8443`. Open that port to your own
network only, not to the internet. The certificate is made on the machine, so
the browser warns once; compare the fingerprint the installer prints. If people
reach the server by a name or address it does not know itself (a DNS name, a
cloud public IP), add `--public-host NAME`. `--local-only` goes back to localhost.

To use your own certificate, put a TLS proxy in front of the localhost server.

### More GPU machines

Install the server with `--https` and copy `/etc/somniwatt/tls/server.crt` from it
to each GPU machine. There, unpack the tarball and install only the agent:

```sh
sudo ./install.sh --agent-only --server https://SERVER:8443 --ca server.crt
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
- `-ca`: trust only this certificate file
- `-sim`, `-sim-nodes` (default 3), `-sim-gpus` (default 4)

Server flags:

- `-addr` (default `127.0.0.1:8090`)
- `-db` (default `somniwatt.db`)
- `-idle-after` (default `10m`)
- `-gpu-hourly-price` (default `2.5`, only an example)
- `-currency` (default `USD`): 3-letter code of that price
- `-tls-cert`, `-tls-key`: serve HTTPS
- `-make-cert FOLDER`, `-cert-host NAME`: write a self-signed certificate and exit

Without a token the server refuses to listen beyond localhost.

An installed server reads its settings from `/etc/somniwatt/server.env`; the
agent reads `/etc/somniwatt/agent.env`. After editing, run
`sudo systemctl restart somniwatt-server somniwatt-agent`.

`SOMNIWATT_TOKEN`: if set on the server, the agent must send it as
`Authorization: Bearer <token>`. The dashboard and the GET routes also accept
it as an HTTP Basic password, with any user name.

## Limits

- 0.1 changes nothing. It only shows advice.
- Data is kept for 30 days.
- The server listens on localhost only unless you ask for HTTPS.
- Not included: user accounts, billing, ML forecasting, DCGM, and Kubernetes
  integration.
- The token is a simple shared secret, not full user login.
- All money and energy numbers are estimates.
