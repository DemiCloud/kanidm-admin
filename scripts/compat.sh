#!/usr/bin/env bash
# Run the compatibility tests against throwaway Kanidm servers on loopback.
# Each server is the published kanidm/server image, unpacked and chrooted in a
# user namespace (no Docker), with an empty database that is deleted afterwards.
# Usage: scripts/compat.sh [VERSION...]
set -euo pipefail
cd "$(dirname "$0")/.."

for tool in curl jq openssl unshare tar sha256sum go; do
	command -v "$tool" >/dev/null || { echo "compat: $tool is needed" >&2; exit 1; }
done

cache=${XDG_CACHE_HOME:-$HOME/.cache}/kanidm-admin-compat
registry=https://registry-1.docker.io/v2/kanidm/server
accept='Accept: application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json'
run='' server='' rootfs='' port=''

stop() {
	# unshare ignores TERM; --kill-child takes the server with it.
	if [ -n "$server" ]; then kill -KILL "$server" 2>/dev/null || true; wait "$server" 2>/dev/null || true; fi
	if [ -n "$run" ]; then rm -rf -- "$run"; fi
	server='' run=''
}
trap stop EXIT

# fetch VERSION: unpack the image once and set rootfs to where it is.
fetch() {
	local token auth index digest manifest dir layer
	token=$(curl -fsS 'https://auth.docker.io/token?service=registry.docker.io&scope=repository:kanidm/server:pull' | jq -r .token)
	auth="Authorization: Bearer $token"
	index=$(curl -fsS -H "$auth" -H "$accept" "$registry/manifests/$1")
	digest=$(jq -r '[.manifests[] | select(.platform.os == "linux" and .platform.architecture == "amd64")][0].digest' <<<"$index")
	dir=$cache/${digest#sha256:}
	rootfs=$dir/rootfs
	if [ -e "$dir/complete" ]; then return; fi
	rm -rf -- "$dir"
	mkdir -p "$rootfs"
	manifest=$(curl -fsS -H "$auth" -H "$accept" "$registry/manifests/$digest")
	for layer in $(jq -r '.layers[].digest' <<<"$manifest"); do
		curl -fsSL -H "$auth" -o "$dir/layer" "$registry/blobs/$layer"
		echo "${layer#sha256:}  $dir/layer" | sha256sum -c --quiet
		tar -xf "$dir/layer" -C "$rootfs" --no-same-owner --exclude='dev/*'
		rm "$dir/layer"
	done
	touch "$dir/complete"
}

# start: run a server from rootfs on a free port, with the passwords of idm_admin
# and admin in $run/password and $run/admin-password.
start() {
	run=$(mktemp -d)
	port=$((20000 + RANDOM % 20000))
	openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 2 \
		-subj /CN=compat-ca -keyout "$run/ca.key" -out "$run/ca.pem" 2>/dev/null
	openssl req -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -subj /CN=localhost \
		-keyout "$run/key.pem" -out "$run/csr" 2>/dev/null
	openssl x509 -req -days 2 -in "$run/csr" -CA "$run/ca.pem" -CAkey "$run/ca.key" -CAcreateserial \
		-extfile <(printf 'subjectAltName=DNS:localhost,IP:127.0.0.1\nbasicConstraints=CA:FALSE\nextendedKeyUsage=serverAuth') \
		-out "$run/cert.pem" 2>/dev/null
	cat "$run/cert.pem" "$run/ca.pem" >"$run/chain.pem"
	cat >"$run/server.toml" <<-EOF
		version = "2"
		bindaddress = "127.0.0.1:$port"
		db_path = "/data/kanidm.db"
		tls_chain = "/data/chain.pem"
		tls_key = "/data/key.pem"
		domain = "localhost"
		origin = "https://localhost:$port"
		adminbindpath = "/data/admin.sock"
	EOF
	unshare -r --mount --pid --fork --kill-child bash -c '
		set -euo pipefail
		root=$1 data=$2 port=$3
		# The image keeps its libraries in /lib, which its loader does not search by itself.
		kanidmd=(chroot "$root" /lib64/ld-linux-x86-64.so.2 --library-path /lib /sbin/kanidmd)
		mkdir -p "$root/data" "$root/dev" "$root/proc"
		mount --bind "$data" "$root/data"
		mount --rbind /dev "$root/dev"
		mount -t proc proc "$root/proc"
		"${kanidmd[@]}" server -c /data/server.toml >"$data/server.log" 2>&1 &
		pid=$!
		for _ in $(seq 120); do
			curl -fs --cacert "$data/ca.pem" "https://localhost:$port/status" >/dev/null && break
			kill -0 "$pid" 2>/dev/null || exit 1
			sleep 0.5
		done
		# Releases before 1.9 have no "scripting" subcommand.
		recover() {
			"${kanidmd[@]}" scripting recover-account -c /data/server.toml "$1" ||
				"${kanidmd[@]}" recover-account -c /data/server.toml -o json "$1"
		}
		recover idm_admin >"$data/recover.json"
		recover admin >"$data/recover-admin.json"
		touch "$data/ready"
		wait
	' compat "$rootfs" "$run" "$port" >"$run/setup.log" 2>&1 &
	server=$!
	for _ in $(seq 180); do
		if [ -e "$run/ready" ] || ! kill -0 "$server" 2>/dev/null; then break; fi
		sleep 0.5
	done
	if [ ! -e "$run/ready" ]; then
		echo "compat: the server did not start" >&2
		tail -n 30 "$run/setup.log" "$run/server.log" >&2 || true
		return 1
	fi
	(
		umask 077
		# Older releases print log lines ahead of the JSON.
		password() { sed -n '/^{/,$p' "$1" | jq -re '.password // .output'; }
		password "$run/recover.json" >"$run/password" &&
			password "$run/recover-admin.json" >"$run/admin-password"
	)
}

[ $# -gt 0 ] || set -- 1.12.4
status=0
for version in "$@"; do
	echo "== kanidm/server:$version"
	fetch "$version"
	start || { status=1; stop; continue; }
	KANIDM_COMPAT_VERSION=$version KANIDM_COMPAT_URL=https://localhost:$port KANIDM_COMPAT_CA=$run/ca.pem KANIDM_COMPAT_PASSWORD_FILE=$run/password KANIDM_COMPAT_ADMIN_PASSWORD_FILE=$run/admin-password \
		go test -count=1 -p 1 -tags compat -run '^TestCompat' -v ./internal/kanidm ./internal/app || status=1
	stop
done
exit "$status"
