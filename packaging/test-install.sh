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

echo "== back to local only, then remove"
sudo ./install.sh --local-only
check http://127.0.0.1:8090
sudo ./install.sh uninstall --purge
[ ! -e /etc/somniwatt ] && [ ! -e /var/lib/somniwatt ] && [ ! -e /usr/local/bin/somniwatt-server ]
echo "all good"
