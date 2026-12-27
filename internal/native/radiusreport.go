package native

import (
	"slices"
	"time"

	"SnmpLens/pkg/radius"
)

// radiusFinding says a finding about a server or an account in the window's language.
func (u *ui) radiusFinding(f radius.Finding) string {
	f.Args = slices.Clone(f.Args)
	link := false
	for i := 0; i+1 < len(f.Args); i += 2 {
		switch text, _ := f.Args[i+1].(string); f.Args[i] {
		case "ms":
			if ms, ok := f.Args[i+1].(float64); ok {
				f.Args[i+1] = lengthText(time.Duration(ms * float64(time.Millisecond)))
			}
		case "link":
			link, _ = f.Args[i+1].(bool)
		case "user":
			f.Args[i+1] = u.anon.shownSecret(text)
		case "detail", "issuer", "name", "names":
			f.Args[i+1] = u.dnsText(text)
		}
	}
	text := u.radiusWords(f)
	if link {
		return u.tr.T("native.radius.found.onLink", "text", text)
	}
	return text
}

func (u *ui) radiusWords(f radius.Finding) string {
	tr, args := u.tr, u.findingArgs(f)
	switch f.Code {
	case "accepted":
		return tr.T("native.radius.found.accepted", args...)
	case "alive":
		return tr.T("native.radius.found.alive", args...)
	case "rejected":
		return tr.T("native.radius.found.rejected", args...)
	case "challenged":
		return tr.T("native.radius.found.challenged")
	case "status.silent":
		return tr.T("native.radius.found.statusSilent", args...)
	case "silent":
		return tr.T("native.radius.found.silent", args...)
	case "stalled.sent":
		return tr.T("native.radius.found.stalledSent", args...)
	case "stalled.large":
		return tr.T("native.radius.found.stalledLarge", args...)
	case "stalled":
		return tr.T("native.radius.found.stalled", args...)
	case "refused":
		return tr.T("native.radius.found.refused", args...)
	case "unreachable":
		return tr.T("native.radius.found.unreachable", args...)
	case "secret":
		return tr.T("native.radius.found.secret")
	case "unreadable":
		return tr.T("native.radius.found.unreadable")
	case "closed":
		return tr.T("native.radius.found.closed")
	case "link.failed":
		return tr.T("native.radius.found.linkFailed", args...)
	case "distrusted":
		return tr.T("native.radius.found.distrusted")
	case "broken":
		return tr.T("native.radius.found.broken", args...)
	case "alert.certificate":
		return tr.T("native.radius.found.alertCertificate")
	case "alert.revoked":
		return tr.T("native.radius.found.alertRevoked")
	case "alert.expired":
		return tr.T("native.radius.found.alertExpired")
	case "alert.authority":
		return tr.T("native.radius.found.alertAuthority")
	case "alert.handshake":
		return tr.T("native.radius.found.alertHandshake")
	case "alert.version":
		return tr.T("native.radius.found.alertVersion")
	case "alert.required":
		return tr.T("native.radius.found.alertRequired")
	case "alert.other":
		return tr.T("native.radius.found.alertOther", args...)
	case "tls.failed":
		return tr.T("native.radius.found.tlsFailed", args...)
	case "chap.hours":
		return tr.T("native.radius.found.chapHours")
	case "chap.disabled":
		return tr.T("native.radius.found.chapDisabled")
	case "chap.expired":
		return tr.T("native.radius.found.chapExpired")
	case "chap.dialin":
		return tr.T("native.radius.found.chapDialin")
	case "chap.password":
		return tr.T("native.radius.found.chapPassword")
	case "chap.other":
		return tr.T("native.radius.found.chapOther", args...)
	case "rejected.name":
		return tr.T("native.radius.found.rejectedName")
	case "rejected.method":
		return tr.T("native.radius.found.rejectedMethod", args...)
	case "rejected.tls":
		return tr.T("native.radius.found.rejectedTls")
	case "rejected.certificate":
		return tr.T("native.radius.found.rejectedCertificate")
	case "rejected.inner":
		return tr.T("native.radius.found.rejectedInner", args...)
	case "rejected.account":
		return tr.T("native.radius.found.rejectedAccount")
	case "unasked":
		return tr.T("native.radius.found.unasked")
	case "unproven":
		return tr.T("native.radius.found.unproven")
	case "noSuccess":
		return tr.T("native.radius.found.noSuccess")
	case "keys.good":
		return tr.T("native.radius.found.keysGood")
	case "keys.missing":
		return tr.T("native.radius.found.keysMissing")
	case "keys.different":
		return tr.T("native.radius.found.keysDifferent")
	case "keys.unchecked":
		return tr.T("native.radius.found.keysUnchecked")
	case "vlan":
		return tr.T("native.radius.found.vlan", args...)
	case "vlan.partial":
		return tr.T("native.radius.found.vlanPartial", args...)
	case "unbound":
		return tr.T("native.radius.found.unbound")
	case "unsigned.eap":
		return tr.T("native.radius.found.unsignedEap")
	case "unsigned":
		return tr.T("native.radius.found.unsigned")
	case "slow":
		return tr.T("native.radius.found.slow", args...)
	case "cert.early":
		return tr.T("native.radius.found.certEarly", args...)
	case "cert.expired":
		return tr.T("native.radius.found.certExpired", args...)
	case "cert.chainExpired":
		return tr.T("native.radius.found.certChainExpired")
	case "cert.alone":
		return tr.T("native.radius.found.certAlone", args...)
	case "cert.authority":
		return tr.T("native.radius.found.certAuthority", args...)
	case "cert.name":
		return tr.T("native.radius.found.certName", args...)
	case "cert.unnamed":
		return tr.T("native.radius.found.certUnnamed")
	case "cert.usage":
		return tr.T("native.radius.found.certUsage")
	case "cert.unsafe":
		return tr.T("native.radius.found.certUnsafe", args...)
	case "cert.pinned":
		return tr.T("native.radius.found.certPinned")
	case "cert.system":
		return tr.T("native.radius.found.certSystem", args...)
	case "cert.given":
		return tr.T("native.radius.found.certGiven", args...)
	case "cert.soon":
		return tr.T("native.radius.found.certSoon", args...)
	case "cert.onlyCN":
		return tr.T("native.radius.found.certOnlyCN")
	case "cert.weakKey":
		return tr.T("native.radius.found.certWeakKey", args...)
	case "cert.weakSignature":
		return tr.T("native.radius.found.certWeakSignature", args...)
	case "tls.old":
		return tr.T("native.radius.found.tlsOld", args...)
	case "client.others":
		return tr.T("native.radius.found.clientOthers")
	case "client.asked":
		return tr.T("native.radius.found.clientAsked")
	}
	return f.Code
}
