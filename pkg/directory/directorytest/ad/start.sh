#!/bin/bash
# The domain CORP.EXAMPLE, with the people of ../people.go, which locks an account after five wrong
# passwords and takes none in clear, as a new Active Directory does.
set -e
rm -f /etc/samba/smb.conf
samba-tool domain provision --realm=CORP.EXAMPLE --domain=CORP --server-role=dc --dns-backend=NONE --host-name=dc1 \
	--adminpass=Adm1n-of-the-domain --option="vfs objects = dfs_samba4 acl_xattr xattr_tdb" >/tmp/provision.txt 2>&1 || { cat /tmp/provision.txt; exit 1; }
mkdir -p /etc/samba/tls
install -m 600 /tls/ad.key /etc/samba/tls/key.pem
sed -i '/\[global\]/a tls enabled = yes\ntls keyfile = /etc/samba/tls/key.pem\ntls certfile = /tls/ad.pem\ntls cafile = /tls/ca.pem\nldap server require strong auth = allow_sasl_over_tls' /etc/samba/smb.conf

t() { samba-tool "$@" >/dev/null; }
t domain passwordsettings set --complexity=off --min-pwd-age=0 --history-length=0 --account-lockout-threshold=5 --account-lockout-duration=1 --reset-account-lockout-after=1
t ou add OU=People
t ou add OU=Groups
person() { t user add "$1" "${4:-Correct-horse-9}" --given-name="$2" --surname="$3" --userou=OU=People; }
person jdoe Jane Doe
person bob Bob Martin
person zoe Zoé Müller
person "josé.o'neil" José "O'Neil (x*)"
person gone Gone Away
person stale Stale Pass
person nogroup No Group
person primary Primary Only
t user add svc-snmplens Service-pass-7 --userou=OU=People

for g in net-admins net-operators net-readers paris-team lyon-team everybody-net net-guests; do t group add $g --groupou=OU=Groups; done
t group addmembers net-admins jdoe
t group addmembers paris-team bob
t group addmembers lyon-team "zoe,josé.o'neil,gone,stale"
t group addmembers net-operators paris-team
t group addmembers net-readers lyon-team,net-operators
t group addmembers net-guests "Domain Users"
t group addmembers everybody-net primary
t user setprimarygroup primary everybody-net
t user disable gone
printf 'dn: CN=Jane Doe,OU=People,DC=corp,DC=example\nchangetype: modify\nreplace: userPrincipalName\nuserPrincipalName: jane.doe@example.com\n' |
	ldbmodify -H /var/lib/samba/private/sam.ldb >/dev/null
t user setpassword stale --newpassword=Correct-horse-9 --must-change-at-next-login

(until ldbsearch -H ldap://localhost -s base -b "" defaultNamingContext 2>/dev/null | grep -q corp; do sleep 1; done; touch /tmp/ready) &
exec samba --foreground --no-process-group -d1
