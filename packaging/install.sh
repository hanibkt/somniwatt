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
                    [--currency CODE] [--token-file FILE]
      Install server and agent on this machine. Without --currency it is
      guessed from the time zone: GBP, EUR or USD.
  sudo ./install.sh --agent-only --server URL [--token-file FILE]
      Install only the agent, sending to a remote server. Without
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
token_file=

while [ $# -gt 0 ]; do
	case $1 in
	uninstall) action=uninstall ;;
	--purge) purge=1 ;;
	--agent-only) agent_only=1 ;;
	--addr | --server | --gpu-hourly-price | --currency | --token-file)
		[ $# -ge 2 ] || die "$1 needs a value"
		case $1 in
		--addr) addr=$2 ;;
		--server) server=$2 ;;
		--gpu-hourly-price) price=$2 ;;
		--currency) currency=$2 ;;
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
if [ "$agent_only" = 1 ] && [ -n "$addr$price$currency" ]; then
	die "--addr, --gpu-hourly-price and --currency are server settings"
fi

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
	http://* | https://*) ;;
	*) die "--server must start with http:// or https://" ;;
	esac
else
	[ -n "$addr" ] || addr=$(setting "$ETC/server.env" SOMNIWATT_ADDR)
	[ -n "$addr" ] || addr=127.0.0.1:8090
	[ -n "$price" ] || price=$(setting "$ETC/server.env" SOMNIWATT_GPU_HOURLY_PRICE)
	[ -n "$price" ] || price=2.5
	[ -n "$currency" ] || currency=$(setting "$ETC/server.env" SOMNIWATT_CURRENCY)
	[ -n "$currency" ] || currency=$(guess_currency)
	case $currency in
	[A-Z][A-Z][A-Z]) ;;
	*) die "--currency must be a 3-letter code such as USD, EUR or GBP" ;;
	esac
	idle=$(setting "$ETC/server.env" SOMNIWATT_IDLE_AFTER)
	[ -n "$idle" ] || idle=10m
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
	server=http://$host:$port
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

printf 'SOMNIWATT_SERVER=%s\n' "$server" >"$ETC/agent.env"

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
SOMNIWATT_IDLE_AFTER=$idle
SETTINGS

	install -m 755 "$src/somniwatt-server" "$BIN/somniwatt-server"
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
ExecStart=$BIN/somniwatt-server -addr \${SOMNIWATT_ADDR} -db $DATA/somniwatt.db -idle-after \${SOMNIWATT_IDLE_AFTER} -gpu-hourly-price \${SOMNIWATT_GPU_HOURLY_PRICE} -currency \${SOMNIWATT_CURRENCY}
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
ExecStart=$BIN/somniwatt-agent -server \${SOMNIWATT_SERVER}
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
	echo "SomniWatt installed. Dashboard: $server"
	[ "$new_token" = 0 ] || echo "A new access token was generated."
	echo "Estimates use $price $currency per GPU hour. Set yours: --gpu-hourly-price, --currency."
	echo "Read the token: sudo cat $ETC/token.env"
	echo "Sign in with any user name and the token as password."
fi
