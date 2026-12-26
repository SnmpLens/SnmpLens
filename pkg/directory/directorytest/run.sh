#!/bin/bash
# Starts the two directories the tests are run on when they are there: a Samba domain controller,
# which is an Active Directory, and an OpenLDAP. Both hold the people of people.go, and speak
# with certificates of an authority made for them.
#
#	run.sh start DIR     builds and starts them, and writes in DIR where they are
#	run.sh stop
#
#	SNMPLENS_TEST_DIRECTORIES=DIR go test ./pkg/directory
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)

certificates() { # DIR
	[ -f "$1/ca.pem" ] && return
	openssl req -x509 -newkey rsa:2048 -nodes -keyout "$1/ca.key" -out "$1/ca.pem" -days 30 -subj "/CN=Example Corp Root CA" 2>/dev/null
	for name in ad ldap; do
		openssl req -newkey rsa:2048 -nodes -keyout "$1/$name.key" -out "$1/$name.csr" -subj "/CN=$name.corp.example" 2>/dev/null
		openssl x509 -req -in "$1/$name.csr" -CA "$1/ca.pem" -CAkey "$1/ca.key" -CAcreateserial -days 30 -out "$1/$name.pem" \
			-extfile <(printf 'subjectAltName=DNS:localhost,IP:127.0.0.1\nextendedKeyUsage=serverAuth') 2>/dev/null
	done
	chmod 644 "$1"/*.key # of nothing else than these two
}

wait_for() { # NAME
	for _ in $(seq 90); do
		docker exec "snmplens-test-$1" test -f /tmp/ready 2>/dev/null && return
		[ -n "$(docker ps -q -f "name=snmplens-test-$1")" ] || break
		sleep 1
	done
	docker logs "snmplens-test-$1" 2>&1 | tail -n 30
	echo "the directory $1 did not start" >&2
	return 1
}

stop() { docker rm -f snmplens-test-ad snmplens-test-ldap >/dev/null 2>&1 || true; }

start() { # DIR
	mkdir -p "$1"
	local dir
	dir=$(cd "$1" && pwd)
	certificates "$dir"
	stop
	docker build -q -t snmplens-test-ad "$here/ad" >/dev/null &
	docker build -q -t snmplens-test-ldap "$here/ldap" >/dev/null &
	wait
	docker run -d --name snmplens-test-ad --hostname dc1 -p 127.0.0.1:55636:636 -p 127.0.0.1:55389:389 -v "$dir:/tls:ro" snmplens-test-ad >/dev/null
	docker run -d --name snmplens-test-ldap -p 127.0.0.1:56636:636 -p 127.0.0.1:56389:389 -v "$dir:/tls:ro" snmplens-test-ldap >/dev/null
	wait_for ldap
	wait_for ad
	echo '{"addresses": ["127.0.0.1:55636"], "reader": "CN=svc-snmplens,OU=People,DC=corp,DC=example"}' >"$dir/ad.json"
	echo '{"addresses": ["127.0.0.1:56636"], "reader": "uid=svc,ou=People,dc=corp,dc=example"}' >"$dir/ldap.json"
	echo "SNMPLENS_TEST_DIRECTORIES=$dir"
}

case "${1:-}" in
start) start "${2:?where to write where they are}" ;;
stop) stop ;;
*) sed -n '2,10s/^# \{0,1\}//p' "$0"; exit 2 ;;
esac
