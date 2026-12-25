package vpn

// What names a fact: the thing it says of a row.
type What int

const (
	LocalIdentity What = iota
	RemoteIdentity
	Mode
	Authentication
	DHGroup
	Encryption
	Hash
	Lifetime
	LifeSize
	NextKeys
	Timeout
	Refreshes
	Domain
	KeyType
	Encapsulation
	CurrentSAs
	InDHGroup
	InEncryption
	InAH
	InESP
	InCompression
	OutDHGroup
	OutEncryption
	OutAH
	OutESP
	OutCompression
	InPackets
	OutPackets
	InDrops
	OutDrops
	InReplays
	InAuthFailures
	InDecryptFailures
	OutAuthFailures
	OutEncryptFailures
	whats // how many there are
)

// Whats is every fact there may be, in the order they are shown.
func Whats() []What {
	out := make([]What, whats)
	for i := range out {
		out[i] = What(i)
	}
	return out
}

// Unit is how a fact is read: a name, or a number of something.
type Unit int

const (
	Named Unit = iota
	Number
	Seconds
	Octets
)

// Unit says how to read the fact.
func (w What) Unit() Unit { return facts[w].unit }

// String is the fact's name in a file.
func (w What) String() string { return facts[w].name }

var facts = [whats]struct {
	name string
	unit Unit
}{
	LocalIdentity:      {"localIdentity", Named},
	RemoteIdentity:     {"remoteIdentity", Named},
	Mode:               {"mode", Named},
	Authentication:     {"authentication", Named},
	DHGroup:            {"dhGroup", Named},
	Encryption:         {"encryption", Named},
	Hash:               {"hash", Named},
	Lifetime:           {"lifetime(s)", Seconds},
	LifeSize:           {"lifetime(octets)", Octets},
	NextKeys:           {"nextKeyExchange(s)", Seconds},
	Timeout:            {"timeout(s)", Seconds},
	Refreshes:          {"refreshes", Number},
	Domain:             {"virtualDomain", Named},
	KeyType:            {"keys", Named},
	Encapsulation:      {"encapsulation", Named},
	CurrentSAs:         {"currentSAs", Number},
	InDHGroup:          {"inDhGroup", Named},
	InEncryption:       {"inEncryption", Named},
	InAH:               {"inAh", Named},
	InESP:              {"inEsp", Named},
	InCompression:      {"inCompression", Named},
	OutDHGroup:         {"outDhGroup", Named},
	OutEncryption:      {"outEncryption", Named},
	OutAH:              {"outAh", Named},
	OutESP:             {"outEsp", Named},
	OutCompression:     {"outCompression", Named},
	InPackets:          {"inPackets", Number},
	OutPackets:         {"outPackets", Number},
	InDrops:            {"inDropped", Number},
	OutDrops:           {"outDropped", Number},
	InReplays:          {"inReplays", Number},
	InAuthFailures:     {"inAuthenticationFailures", Number},
	InDecryptFailures:  {"inDecryptionFailures", Number},
	OutAuthFailures:    {"outAuthenticationFailures", Number},
	OutEncryptFailures: {"outEncryptionFailures", Number},
}
