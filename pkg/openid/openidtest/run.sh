#!/bin/bash
# Starts the provider the tests are run on when it is there: a Keycloak that shows a certificate
# of an authority made for it. Each test makes a realm of its own in it (bench.go).
#
#	run.sh start DIR     starts it, and writes in DIR where it is
#	run.sh stop
#
#	SNMPLENS_TEST_PROVIDER=DIR go test ./pkg/openid
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
name=snmplens-test-keycloak

certificates() { # DIR
	[ -f "$1/ca.pem" ] && return
	openssl req -x509 -newkey rsa:2048 -nodes -keyout "$1/ca.key" -out "$1/ca.pem" -days 30 -subj "/CN=Example Corp Root CA" -addext keyUsage=critical,keyCertSign 2>/dev/null
	openssl req -newkey rsa:2048 -nodes -keyout "$1/keycloak.key" -out "$1/keycloak.csr" -subj "/CN=sso.corp.example" 2>/dev/null
	openssl x509 -req -in "$1/keycloak.csr" -CA "$1/ca.pem" -CAkey "$1/ca.key" -CAcreateserial -days 30 -out "$1/keycloak.pem" \
		-extfile <(printf 'subjectAltName=DNS:localhost,IP:127.0.0.1\nextendedKeyUsage=serverAuth') 2>/dev/null
	chmod 644 "$1"/*.key # of nothing else than this
}

stop() { docker rm -f "$name" >/dev/null 2>&1 || true; }

start() { # DIR
	mkdir -p "$1"
	local dir at=https://localhost:57443
	dir=$(cd "$1" && pwd)
	certificates "$dir"
	stop
	docker build -q -t "$name" "$here/keycloak" >/dev/null
	docker run -d --name "$name" -p 127.0.0.1:57443:8443 -v "$dir:/tls:ro" \
		-e KC_BOOTSTRAP_ADMIN_USERNAME=admin -e KC_BOOTSTRAP_ADMIN_PASSWORD=Admin-of-the-tests-1 "$name" \
		--hostname="$at" --https-certificate-file=/tls/keycloak.pem --https-certificate-key-file=/tls/keycloak.key >/dev/null
	for _ in $(seq 120); do
		if curl -sf --cacert "$dir/ca.pem" "$at/realms/master/.well-known/openid-configuration" >/dev/null; then
			echo "{\"at\": \"$at\", \"admin\": \"admin\", \"password\": \"Admin-of-the-tests-1\"}" >"$dir/keycloak.json"
			echo "SNMPLENS_TEST_PROVIDER=$dir"
			return
		fi
		[ -n "$(docker ps -q -f "name=$name")" ] || break
		sleep 1
	done
	docker logs "$name" 2>&1 | tail -n 30
	echo "the provider did not start" >&2
	return 1
}

case "${1:-}" in
start) start "${2:?where to write where it is}" ;;
stop) stop ;;
*) sed -n '2,9s/^# \{0,1\}//p' "$0"; exit 2 ;;
esac
