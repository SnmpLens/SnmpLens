#!/bin/bash
# An OpenLDAP of dc=corp,dc=example with the people of ../people.go and a password policy, that takes
# no password in clear.
set -e
D=/srv/ldap
mkdir -p $D/db
install -m 600 /tls/ldap.key $D/key.pem
cat >$D/slapd.conf <<C
include /etc/ldap/schema/core.schema
include /etc/ldap/schema/cosine.schema
include /etc/ldap/schema/inetorgperson.schema
include /etc/ldap/schema/nis.schema
modulepath /usr/lib/ldap
moduleload back_mdb
moduleload ppolicy
pidfile $D/pid
TLSCACertificateFile /tls/ca.pem
TLSCertificateFile /tls/ldap.pem
TLSCertificateKeyFile $D/key.pem
security simple_bind=128
database mdb
suffix "dc=corp,dc=example"
rootdn "cn=manager,dc=corp,dc=example"
directory $D/db
index objectClass,uid,entryUUID eq
access to attrs=userPassword by self write by anonymous auth by * none
access to * by users read by * none
overlay ppolicy
ppolicy_default "cn=default,ou=policies,dc=corp,dc=example"
C
B=dc=corp,dc=example
{
	printf 'dn: %s\nobjectClass: dcObject\nobjectClass: organization\no: Example Corp\ndc: corp\n\n' $B
	for ou in people groups policies; do printf 'dn: ou=%s,%s\nobjectClass: organizationalUnit\nou: %s\n\n' $ou $B $ou; done
	printf 'dn: cn=default,ou=policies,%s\nobjectClass: device\nobjectClass: pwdPolicy\ncn: default\npwdAttribute: userPassword\npwdLockout: TRUE\npwdMaxFailure: 5\npwdMustChange: TRUE\n\n' $B
	printf 'dn: uid=svc,ou=people,%s\nobjectClass: account\nobjectClass: simpleSecurityObject\nuid: svc\nuserPassword: Service-pass-7\n\n' $B
	person() { # UID SN CN [ATTRIBUTE]
		printf 'dn: uid=%s,ou=people,%s\nobjectClass: inetOrgPerson\nuid: %s\nsn: %s\ncn: %s\nuserPassword: Correct-horse-9\n%s\n\n' "$1" $B "$1" "$2" "$3" "${4:-pwdChangedTime: 20261226151541Z}"
	}
	person jdoe Doe "Jane Doe"
	person bob Martin "Bob Martin"
	person zoe Müller "Zoé Müller"
	person "josé.o'neil" "O'Neil" "José O'Neil (x*)"
	person gone Away "Gone Away" "pwdAccountLockedTime: 000001010000Z"
	person stale Pass "Stale Pass" "pwdReset: TRUE"
	person nogroup Group "No Group"
	group() { # CN CLASS ATTRIBUTE MEMBER...
		printf 'dn: cn=%s,ou=groups,%s\nobjectClass: %s\ncn: %s\n' "$1" $B "$2" "$1"
		[ "$2" = posixGroup ] && echo "gidNumber: 700"
		local of=$3
		shift 3
		for m in "$@"; do echo "$of: $m"; done
		echo
	}
	p() { echo "uid=$1,ou=people,$B"; }
	g() { echo "cn=$1,ou=groups,$B"; }
	group net-admins groupOfNames member "$(p jdoe)"
	group paris-team groupOfNames member "$(p bob)"
	group lyon-team groupOfUniqueNames uniqueMember "$(p zoe)" "$(p "josé.o'neil")" "$(p gone)" "$(p stale)"
	group net-operators groupOfNames member "$(g paris-team)"
	group net-readers groupOfUniqueNames uniqueMember "$(g lyon-team)" "$(g net-operators)"
	group everybody-net posixGroup memberUid nogroup
} | while IFS= read -r line; do
	# LDIF has what is not ASCII in base64 (RFC 2849).
	if printf %s "$line" | LC_ALL=C grep -q '[^ -~]'; then
		printf '%s:: %s\n' "${line%%: *}" "$(printf %s "${line#*: }" | base64 -w0)"
	else
		printf '%s\n' "$line"
	fi
done >$D/fill.ldif
slapadd -f $D/slapd.conf -l $D/fill.ldif
(until (exec 3<>/dev/tcp/127.0.0.1/636) 2>/dev/null; do sleep 0.3; done; touch /tmp/ready) &
exec slapd -d stats -f $D/slapd.conf -h "ldap:/// ldaps:///"
