#!/bin/sh
# SomniWatt installer. Run from the unpacked release tarball.
set -eu
umask 022

BIN=/usr/local/bin
ETC=/etc/somniwatt
DATA=/var/lib/somniwatt
UNITS=/etc/systemd/system
USER_NAME=somniwatt

usage() {
	cat <<USAGE
Usage:
  sudo ./install.sh [--addr HOST:PORT] [--gpu-hourly-price N]
                    [--currency CODE] [--country CODE] [--token-file FILE]
                    [--slurm [--allow-actions]] [--no-slurm]
      Install server and agent on this machine. Without --currency it is
      guessed from the time zone: GBP, EUR or USD.
  sudo ./install.sh --https [--public-host NAME] [...]
      Also open the dashboard to the network, encrypted, on port 8443, for
      machines without a screen. NAME is an extra name or address people use
      to reach this machine. --local-only goes back to this machine only.
  sudo ./install.sh --agent-only --server URL [--ca FILE] [--token-file FILE]
      Install only the agent, sending to a remote server. --ca is a copy of
      that server's /etc/somniwatt/tls/server.crt (made by --https). Without
      --token-file it asks for the server's token.
  sudo ./install.sh uninstall [--purge]
      Remove services and binaries. --purge also removes data, settings,
      the token and the service user.
USAGE
}

die() {
	echo "install.sh: $*" >&2
	exit 1
}

action=install
agent_only=0
purge=0
addr=
server=
price=
currency=
country=
slurm=
actions=
https=
public_host=
ca=
token_file=

while [ $# -gt 0 ]; do
	case $1 in
	uninstall) action=uninstall ;;
	--purge) purge=1 ;;
	--agent-only) agent_only=1 ;;
	--https) https=1 ;;
	--slurm) slurm=on ;;
	--no-slurm) slurm=off ;;
	--allow-actions) actions=true ;;
	--local-only) https=0 ;;
	--addr | --server | --gpu-hourly-price | --currency | --country | --public-host | --ca | --token-file)
		[ $# -ge 2 ] || die "$1 needs a value"
		case $1 in
		--addr) addr=$2 ;;
		--server) server=$2 ;;
		--gpu-hourly-price) price=$2 ;;
		--currency) currency=$2 ;;
		--country) country=$2 ;;
		--public-host) public_host=$2 ;;
		--ca) ca=$2 ;;
		--token-file) token_file=$2 ;;
		esac
		shift
		;;
	-h | --help)
		usage
		exit 0
		;;
	*)
		usage >&2
		die "unknown argument: $1"
		;;
	esac
	shift
done

[ "$purge" = 0 ] || [ "$action" = uninstall ] || die "--purge only works with uninstall"
[ -z "$server" ] || [ "$agent_only" = 1 ] || die "--server only works with --agent-only"
if [ "$agent_only" = 1 ] && [ -n "$addr$price$currency$country$slurm$actions$https$public_host" ]; then
	die "--addr, --gpu-hourly-price, --currency, --country, --slurm, --no-slurm, --allow-actions, --https, --local-only and --public-host are server settings"
fi
[ -z "$ca" ] || [ "$agent_only" = 1 ] || die "--ca only works with --agent-only"
[ -z "$ca" ] || [ -r "$ca" ] || die "cannot read $ca"
case $public_host in
*[!A-Za-z0-9.:-]*) die "--public-host must be a name or an address" ;;
esac

[ "$(uname -s)" = Linux ] || die "only Linux is supported"
[ "$(uname -m)" = x86_64 ] || die "only x86_64 is supported, this is $(uname -m)"
if [ ! -d /run/systemd/system ] || ! command -v systemctl >/dev/null 2>&1; then
	die "systemd is required and is not running here"
fi
[ "$(id -u)" = 0 ] || die "run as root: sudo ./install.sh"

remove_unit() {
	name=${1:?}
	if [ -f "${UNITS:?}/$name.service" ]; then
		systemctl disable --now "$name.service"
		rm -f "${UNITS:?}/${name:?}.service"
	fi
	rm -f "${BIN:?}/${name:?}"
}

if [ "$action" = uninstall ]; then
	remove_unit somniwatt-agent
	remove_unit somniwatt-server
	systemctl daemon-reload
	if [ "$purge" = 1 ]; then
		rm -rf /var/lib/somniwatt /etc/somniwatt
		if id "$USER_NAME" >/dev/null 2>&1; then
			userdel "$USER_NAME"
		fi
		echo "SomniWatt removed, including data and token."
	else
		echo "SomniWatt removed. Kept $DATA and $ETC (--purge removes them)."
	fi
	exit 0
fi

# Read KEY from an env file written by this script; empty if absent.
setting() {
	[ -f "$1" ] || return 0
	sed -n "s/^$2=//p" "$1" | head -n 1
}

# The currency of the region this machine's time zone is in. Many servers run
# on UTC, which says nothing: USD then.
guess_currency() {
	case $(timedatectl show -p Timezone --value 2>/dev/null || readlink /etc/localtime) in
	*Europe/London | *Europe/Belfast | *Europe/Jersey | *Europe/Guernsey | *Europe/Isle_of_Man) echo GBP ;;
	*Europe/Amsterdam | *Europe/Athens | *Europe/Berlin | *Europe/Bratislava | *Europe/Brussels | \
		*Europe/Busingen | *Europe/Dublin | *Europe/Helsinki | *Europe/Lisbon | *Europe/Ljubljana | \
		*Europe/Luxembourg | *Europe/Madrid | *Europe/Malta | *Europe/Monaco | *Europe/Paris | \
		*Europe/Riga | *Europe/Rome | *Europe/Sofia | *Europe/Tallinn | *Europe/Vienna | \
		*Europe/Vilnius | *Europe/Zagreb | *Asia/Nicosia) echo EUR ;;
	*) echo USD ;;
	esac
}

src=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
[ -f "$src/somniwatt-agent" ] || die "somniwatt-agent not found next to install.sh"
[ "$agent_only" = 1 ] || [ -f "$src/somniwatt-server" ] ||
	die "somniwatt-server not found next to install.sh"

if [ "$agent_only" = 1 ]; then
	[ -n "$server" ] || server=$(setting "$ETC/agent.env" SOMNIWATT_SERVER)
	[ -n "$server" ] || die "--agent-only needs --server URL"
	case $server in
	*[!]A-Za-z0-9.:/_[-]*) die "--server has characters that are not allowed" ;;
	https://*) ;;
	http://*) [ -z "$ca" ] || die "--ca needs an https:// server" ;;
	*) die "--server must start with http:// or https://" ;;
	esac
else
	# Without a flag, keep what is installed. Changing the mode resets the address.
	had_https=0
	[ -z "$(setting "$ETC/server.env" SOMNIWATT_TLS_CERT)" ] || had_https=1
	[ -n "$https" ] || https=$had_https
	[ -z "$public_host" ] || [ "$https" = 1 ] || die "--public-host only works with --https"
	[ -n "$addr" ] || [ "$https" != "$had_https" ] || addr=$(setting "$ETC/server.env" SOMNIWATT_ADDR)
	if [ "$https" = 1 ]; then
		[ -n "$addr" ] || addr=0.0.0.0:8443
		scheme=https
		tls_cert=$ETC/tls/server.crt
		tls_key=$ETC/tls/server.key
	else
		[ -n "$addr" ] || addr=127.0.0.1:8090
		scheme=http
		tls_cert=
		tls_key=
	fi
	[ -n "$price" ] || price=$(setting "$ETC/server.env" SOMNIWATT_GPU_HOURLY_PRICE)
	[ -n "$price" ] || price=2.5
	[ -n "$currency" ] || currency=$(setting "$ETC/server.env" SOMNIWATT_CURRENCY)
	[ -n "$currency" ] || currency=$(guess_currency)
	case $currency in
	[A-Z][A-Z][A-Z]) ;;
	*) die "--currency must be a 3-letter code such as USD, EUR or GBP" ;;
	esac
	[ -n "$country" ] || country=$(setting "$ETC/server.env" SOMNIWATT_COUNTRY)
	case $country in
	'' | [A-Za-z][A-Za-z]) ;;
	*) die "--country must be a 2-letter code such as FR" ;;
	esac
	# Approving actions is never kept by accident: --slurm without --allow-actions ends it.
	if [ -z "$slurm" ]; then
		slurm=$(setting "$ETC/server.env" SOMNIWATT_SLURM)
		[ -n "$actions" ] || actions=$(setting "$ETC/server.env" SOMNIWATT_ALLOW_ACTIONS)
	fi
	[ -n "$slurm" ] || slurm=off
	[ -n "$actions" ] || actions=false
	[ "$actions" = false ] || [ "$slurm" = on ] || die "--allow-actions needs --slurm"
	[ "$slurm" = off ] || command -v scontrol >/dev/null 2>&1 || die "--slurm needs the scontrol command on this machine"
	idle=$(setting "$ETC/server.env" SOMNIWATT_IDLE_AFTER)
	[ -n "$idle" ] || idle=10m
	warm=$(setting "$ETC/server.env" SOMNIWATT_WARM_NODES)
	sleep_after=$(setting "$ETC/server.env" SOMNIWATT_SLEEP_AFTER)
	wake=$(setting "$ETC/server.env" SOMNIWATT_WAKE_TIME)
	[ -n "$warm" ] || warm=1
	[ -n "$sleep_after" ] || sleep_after=30m
	[ -n "$wake" ] || wake=5m
	case $addr in
	*[!]A-Za-z0-9.:[-]*) die "--addr has characters that are not allowed" ;;
	*:*) ;;
	*) die "--addr must be HOST:PORT" ;;
	esac
	case $price in
	'' | *[!0-9.]* | *.*.* | .) die "--gpu-hourly-price must be a number" ;;
	esac
	port=${addr##*:}
	host=${addr%:*}
	case $host in
	'' | 0.0.0.0 | '[::]') host=127.0.0.1 ;;
	esac
	server=$scheme://$host:$port
fi

# Token: a given file wins, then the installed one. Otherwise the server
# install makes one and the agent-only install asks for the server's.
token=
if [ -n "$token_file" ]; then
	[ -r "$token_file" ] || die "cannot read $token_file"
	token=$(sed -n '1s/^SOMNIWATT_TOKEN=//;1p' "$token_file")
	[ -n "$token" ] || die "$token_file is empty"
else
	token=$(setting "$ETC/token.env" SOMNIWATT_TOKEN)
fi
new_token=0
if [ -z "$token" ]; then
	if [ "$agent_only" = 1 ]; then
		[ -t 0 ] || die "--agent-only needs --token-file when there is no terminal"
		printf 'Server token: ' >&2
		trap 'stty echo' EXIT
		trap 'exit 1' INT TERM
		stty -echo
		read -r token || token=
		stty echo
		trap - EXIT INT TERM
		echo >&2
		[ -n "$token" ] || die "no token given"
	else
		token=$(od -An -N32 -tx1 /dev/urandom | tr -d ' \n')
		[ "${#token}" = 64 ] || die "could not generate a token"
		new_token=1
	fi
fi
case $token in
*[!A-Za-z0-9._~+/=-]*) die "the token has characters that are not allowed" ;;
esac

install -d -m 755 "$BIN" "$ETC"
# Created private, never readable by others, not even for a moment.
(
	umask 077
	printf 'SOMNIWATT_TOKEN=%s\n' "$token" >"$ETC/token.env"
)
chown root:root "$ETC/token.env"
chmod 600 "$ETC/token.env"

if [ "$agent_only" = 1 ]; then
	agent_ca=
	if [ -n "$ca" ]; then
		install -m 644 "$ca" "$ETC/agent-ca.crt"
		agent_ca=$ETC/agent-ca.crt
	elif [ "$server" = "$(setting "$ETC/agent.env" SOMNIWATT_SERVER)" ]; then
		agent_ca=$(setting "$ETC/agent.env" SOMNIWATT_CA)
	fi
else
	agent_ca=$tls_cert
fi
cat >"$ETC/agent.env" <<SETTINGS
SOMNIWATT_SERVER=$server
SOMNIWATT_CA=$agent_ca
SETTINGS

if [ "$agent_only" = 1 ]; then
	# A machine that had the full install keeps its data.
	remove_unit somniwatt-server
else
	if ! id "$USER_NAME" >/dev/null 2>&1; then
		nologin=$(command -v nologin || echo /bin/false)
		useradd --system --user-group --no-create-home --home-dir "$DATA" \
			--shell "$nologin" "$USER_NAME"
	fi
	install -d -m 750 -o "$USER_NAME" -g "$USER_NAME" "$DATA"
	chown -R "$USER_NAME:$USER_NAME" "$DATA"

	cat >"$ETC/server.env" <<SETTINGS
SOMNIWATT_ADDR=$addr
SOMNIWATT_GPU_HOURLY_PRICE=$price
SOMNIWATT_CURRENCY=$currency
SOMNIWATT_COUNTRY=$country
SOMNIWATT_SLURM=$slurm
SOMNIWATT_ALLOW_ACTIONS=$actions
SOMNIWATT_WARM_NODES=$warm
SOMNIWATT_SLEEP_AFTER=$sleep_after
SOMNIWATT_WAKE_TIME=$wake
SOMNIWATT_IDLE_AFTER=$idle
SOMNIWATT_TLS_CERT=$tls_cert
SOMNIWATT_TLS_KEY=$tls_key
SETTINGS

	install -m 755 "$src/somniwatt-server" "$BIN/somniwatt-server"
	fingerprint=
	if [ "$https" = 1 ]; then
		install -d -m 755 "$ETC/tls"
		if [ ! -f "$tls_cert" ] || [ ! -f "$tls_key" ] || [ -n "$public_host" ]; then
			fingerprint=$("$BIN/somniwatt-server" -make-cert "$ETC/tls" -cert-host "$public_host")
		fi
		chown "root:$USER_NAME" "$tls_key"
		chmod 640 "$tls_key"
	fi
	cat >"$UNITS/somniwatt-server.service" <<UNIT
[Unit]
Description=SomniWatt server
After=network-online.target
Wants=network-online.target

[Service]
User=$USER_NAME
Group=$USER_NAME
EnvironmentFile=$ETC/token.env
EnvironmentFile=$ETC/server.env
ExecStart=$BIN/somniwatt-server -addr \${SOMNIWATT_ADDR} -db $DATA/somniwatt.db -idle-after \${SOMNIWATT_IDLE_AFTER} -gpu-hourly-price \${SOMNIWATT_GPU_HOURLY_PRICE} -currency \${SOMNIWATT_CURRENCY} -country \${SOMNIWATT_COUNTRY} -slurm \${SOMNIWATT_SLURM} -allow-actions=\${SOMNIWATT_ALLOW_ACTIONS} -warm-nodes \${SOMNIWATT_WARM_NODES} -sleep-after \${SOMNIWATT_SLEEP_AFTER} -wake-time \${SOMNIWATT_WAKE_TIME} -tls-cert \${SOMNIWATT_TLS_CERT} -tls-key \${SOMNIWATT_TLS_KEY}
WorkingDirectory=$DATA
Restart=on-failure
RestartSec=5
UMask=0077

NoNewPrivileges=yes
CapabilityBoundingSet=
ProtectSystem=strict
ReadWritePaths=$DATA
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
ProtectClock=yes
ProtectHostname=yes
ProtectProc=invisible
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX
RestrictNamespaces=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
LockPersonality=yes
MemoryDenyWriteExecute=yes
SystemCallArchitectures=native
SystemCallFilter=@system-service

[Install]
WantedBy=multi-user.target
UNIT
fi

install -m 755 "$src/somniwatt-agent" "$BIN/somniwatt-agent"
# nvidia-smi runs as root first ("+") because it creates the /dev/nvidia*
# nodes on headless machines; "-" ignores its failure.
cat >"$UNITS/somniwatt-agent.service" <<UNIT
[Unit]
Description=SomniWatt agent
After=network-online.target somniwatt-server.service
Wants=network-online.target

[Service]
DynamicUser=yes
SupplementaryGroups=video
EnvironmentFile=$ETC/token.env
EnvironmentFile=$ETC/agent.env
ExecStartPre=-+/usr/bin/nvidia-smi -L
ExecStart=$BIN/somniwatt-agent -server \${SOMNIWATT_SERVER} -ca \${SOMNIWATT_CA}
Restart=always
RestartSec=10

NoNewPrivileges=yes
CapabilityBoundingSet=
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictNamespaces=yes
RestrictSUIDSGID=yes
LockPersonality=yes

[Install]
WantedBy=multi-user.target
UNIT

systemctl daemon-reload
services=somniwatt-agent
[ "$agent_only" = 1 ] || services="somniwatt-server somniwatt-agent"
for s in $services; do
	systemctl enable "$s.service"
	systemctl restart "$s.service"
done

sleep 3
failed=0
for s in $services; do
	if ! systemctl is-active --quiet "$s.service"; then
		echo "$s is not running. See: sudo journalctl -u $s" >&2
		failed=1
	fi
done
command -v nvidia-smi >/dev/null 2>&1 ||
	echo "Warning: nvidia-smi not found. The agent needs the NVIDIA driver." >&2
case $server in
http://127.* | http://localhost* | http://\[::1\]* | https://*) ;;
*) echo "Warning: $server is plain HTTP; the token crosses the network unencrypted." >&2 ;;
esac
[ "$failed" = 0 ] || exit 1

if [ "$agent_only" = 1 ]; then
	echo "Agent installed, sending to $server."
	echo "Check that it is accepted: sudo journalctl -u somniwatt-agent"
else
	if [ "$https" = 1 ]; then
		reach=${public_host:-$(hostname -I 2>/dev/null | cut -d' ' -f1)}
		[ -n "$reach" ] || reach=$(uname -n)
		case $reach in *:*) reach="[$reach]" ;; esac
		echo "SomniWatt installed. From another computer: https://$reach:$port"
		echo "Port $port must be open in the firewall, to your network only."
		echo "The browser warns once, because the certificate was made on this machine."
		if [ -n "$fingerprint" ]; then
			echo "A new certificate was made; compare its SHA-256 in the browser:"
			echo "  $fingerprint"
			echo "Agents on other machines need a copy of it: $tls_cert"
		fi
	else
		echo "SomniWatt installed. Dashboard on this machine: $server"
		echo "No screen here? On your own computer run:"
		echo "  ssh -N -L 8090:$host:$port ${SUDO_USER:-USER}@$(uname -n)"
		echo "then open http://127.0.0.1:8090. Or install again with --https."
	fi
	[ "$new_token" = 0 ] || echo "A new access token was generated."
	echo "Estimates use $price $currency per GPU hour. Set yours: --gpu-hourly-price, --currency."
	if [ "$slurm" = on ]; then
		echo "Reads running jobs from Slurm: job number, team, start and GPUs only."
		if [ "$actions" = true ]; then
			echo "Approved actions are on. The Slurm user $USER_NAME must be an operator for them to work."
		fi
	fi
	echo "Read the token: sudo cat $ETC/token.env"
	echo "Sign in with any user name and the token as password."
fi
