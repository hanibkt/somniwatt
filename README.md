# SomniWatt

See what your idle GPUs cost.

**Early version.** Tested with simulated GPUs and a made-up Slurm. Not yet run on a real GPU or a
real Slurm cluster. Reports from real machines are very welcome: see [CONTRIBUTING](CONTRIBUTING.md).

SomniWatt is for teams that rent or own NVIDIA GPUs. It shows how much money
and energy idle GPUs waste, and what you could do about it.

## What it does

- **Measures** every GPU: work, memory, temperature, power, and what idle time costs.
- **Proves before acting.** It replays your own last 14 days and shows how many GPU hours
  sleeping idle machines would have freed, and which work would have waited.
- **Advises** in plain words: which job holds GPUs it does not use, which machine could sleep.
- **Links GPUs to teams**, with Slurm.
- **Estimates CO2**, and the power that could be cut without touching any work.
- **Acts only if you allow it**, and only when a person approves. It can put a free machine to
  sleep, or wake it, through Slurm's own power saving. It never cancels a job.

By default it only observes and changes nothing.

## What it never sees

The agent sends GPU counters only: number, model, work, memory amount, temperature and power. From
Slurm the server keeps the job number, the team (account), the start time and the GPUs held. It
does not keep user names, job names, commands, scripts or paths, and never reads files or the
contents of GPU memory. Nothing leaves your servers. If your Slurm accounts are named after
people, the team shown is a person: use group accounts.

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

Get `somniwatt-VERSION-linux-amd64.tar.gz` from the
[releases](https://github.com/hanibkt/somniwatt/releases), copy it to the machine, then:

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

- A GPU is **idle** when it works less than 5 % of the time for `idle-after`.
- Each idle machine has a level: **warm** (kept ready, `warm-nodes`), **light** (on, could be
  unloaded) or **deep** (idle for `sleep-after`, could be off).
- When use rises by 15 points or more in 5 minutes, every idle machine is kept ready.
- A machine whose GPUs a job holds is never told to sleep.
- A machine with no sample for 30 s is `offline` and gets no advice.

## Slurm

On a machine where `scontrol` works:

```sh
sudo ./install.sh --slurm --country FR
```

Add `--allow-actions` to approve sleep and wake from the dashboard. This needs Slurm's power saving
(`SuspendProgram`, `ResumeProgram`) to be set up, and the right for the `somniwatt` user to update
nodes. Before each sleep SomniWatt asks Slurm again whether the machine is free.
Not yet tried on a real Slurm cluster.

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
- `-country` or `-carbon-g-per-kwh`: for the CO2 estimate
- `-warm-nodes` (default 1), `-sleep-after` (default `30m`), `-wake-time` (default `5m`)
- `-slurm` (`off`, `on`, or `sim` for a demo), `-allow-actions`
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

- The replay is an estimate: freed hours are worth money only if they are sold or used.
- CO2 uses yearly national averages from Ember, processed by Our World in Data (CC BY 4.0).
- Power that could be cut is a measurement. Selling it to a grid operator is a contract you make.
- Anyone with the token can approve actions, and the agents have it too: protect it.
- A job name with a line break in it can forge a job record and distort the figures per team. It
  cannot put a machine to sleep: Slurm is asked again before each action.
- Data is kept for 30 days.
- The server listens on localhost only unless you ask for HTTPS.
- Not included: user accounts, billing, ML forecasting, DCGM, and Kubernetes
  integration.
- The token is a simple shared secret, not full user login.
- All money and energy numbers are estimates.

## License

[Apache License 2.0](LICENSE)
