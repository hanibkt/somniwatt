#!/bin/sh
# Real install test for a throwaway machine (CI): installs with simulated GPUs,
# checks both access modes, then removes everything. Run from the unpacked tarball.
set -eu
[ "${CI:-}" = true ] || { echo "only for CI: it installs and purges SomniWatt" >&2; exit 1; }

drop=/etc/systemd/system/somniwatt-agent.service.d
sudo mkdir -p "$drop"
sudo tee "$drop/sim.conf" >/dev/null <<'UNIT'
[Service]
ExecStart=
ExecStart=/usr/local/bin/somniwatt-agent -sim -interval 1s -server ${SOMNIWATT_SERVER} -ca ${SOMNIWATT_CA}
UNIT

# check URL [curl option...]: refused without the token, 12 GPUs with it.
check() {
	url=$1
	shift
	code=$(curl -s "$@" -o /dev/null -w '%{http_code}' "$url/v1/overview")
	[ "$code" = 401 ] || { echo "$url without token: $code" >&2; exit 1; }
	token=$(sudo sed -n 's/^SOMNIWATT_TOKEN=//p' /etc/somniwatt/token.env)
	for _ in 1 2 3 4 5 6 7 8 9 10; do
		gpus=$(curl -sf "$@" -u "ci:$token" "$url/v1/overview" | jq .totals.gpus)
		[ "$gpus" != 12 ] || break
		sleep 1
	done
	[ "$gpus" = 12 ] || { echo "$url: $gpus GPUs" >&2; sudo journalctl -u 'somniwatt-*' --no-pager | tail -40; exit 1; }
	curl -sf "$@" -u "ci:$token" "$url/" | grep -q SomniWatt
	curl -sf "$@" -u "ci:$token" "$url/v1/report?days=1" | grep -q "GPU idle report"
	echo "ok: $url"
}

echo "== local only"
sudo ./install.sh --currency EUR
check http://127.0.0.1:8090

echo "== https, reached by the machine's network address"
sudo ./install.sh --https --public-host gpu.example.com
ip=$(hostname -I | cut -d' ' -f1)
check "https://$ip:8443" --cacert /etc/somniwatt/tls/server.crt
check https://gpu.example.com:8443 --cacert /etc/somniwatt/tls/server.crt --resolve gpu.example.com:8443:127.0.0.1
sudo grep -qx SOMNIWATT_CURRENCY=EUR /etc/somniwatt/server.env

echo "== run again: keeps https and certificate"
before=$(sha256sum /etc/somniwatt/tls/server.crt)
sudo ./install.sh
[ "$before" = "$(sha256sum /etc/somniwatt/tls/server.crt)" ]
check "https://$ip:8443" --cacert /etc/somniwatt/tls/server.crt

echo "== Slurm, with a made-up scontrol: private fields must not come out"
sudo tee /usr/local/bin/scontrol >/dev/null <<'FAKE'
#!/bin/sh
echo "JobId=77 JobName=secret-project UserId=alice(1001) GroupId=lab(100) Account=vision JobState=RUNNING StartTime=2026-01-01T10:00:00 NodeList=sim-node-1 BatchHost=sim-node-1 Nodes=sim-node-1 CPU_IDs=0-3 Mem=0 GRES=gpu:a100:4(IDX:0-3) Command=/home/alice/secret.sh WorkDir=/home/alice"
FAKE
sudo chmod 755 /usr/local/bin/scontrol
sudo ./install.sh --slurm --country FR
check "https://$ip:8443" --cacert /etc/somniwatt/tls/server.crt
sleep 3
api() { curl -sf --cacert /etc/somniwatt/tls/server.crt -u "ci:$token" "https://$ip:8443/v1/$1"; }
api overview | jq -e '.slurm == "ok" and .carbon.gPerKWh > 0 and .actionsAllowed == false and any(.nodes[].gpus[]; .team == "vision")' >/dev/null
for page in overview recommendations teams savings actions "report?days=1"; do
	api "$page" >"/tmp/sw-page"
	! grep -qi 'alice\|secret' /tmp/sw-page || { echo "private data in $page" >&2; exit 1; }
done
! sudo grep -aqi 'alice\|secret-project' /var/lib/somniwatt/somniwatt.db* || { echo "private data in the database" >&2; exit 1; }
! sudo journalctl -u somniwatt-server --no-pager | grep -qi 'alice\|secret-project' || { echo "private data in the log" >&2; exit 1; }
sudo rm /usr/local/bin/scontrol
sudo ./install.sh --no-slurm
echo "ok: no private data"

echo "== back to local only, then remove"
sudo ./install.sh --local-only
check http://127.0.0.1:8090
sudo ./install.sh uninstall --purge
[ ! -e /etc/somniwatt ] && [ ! -e /var/lib/somniwatt ] && [ ! -e /usr/local/bin/somniwatt-server ]
echo "all good"
