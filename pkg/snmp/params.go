package snmp

// SnmpRequest groups common SNMP parameters into a single struct for Wails bindings.
type SnmpRequest struct {
	Targets   []string `json:"targets"`
	OID       string   `json:"oid"`
	Community string   `json:"community"`
	Version   string   `json:"version"`
	Port      int      `json:"port"`
	Timeout   int      `json:"timeout"`
	Retries   int      `json:"retries"`
	V3        V3Params `json:"v3"`
	// Repetitions is how many values one request of a walk asks for at most, 0 for
	// walkRepetitions: some devices leave a request for as many unanswered. The
	// classic window has nothing to say it with.
	Repetitions int `json:"-"`
}

// SetRequest extends SnmpRequest with SET-specific fields.
type SetRequest struct {
	SnmpRequest
	Value     string `json:"value"`
	ValueType string `json:"valueType"`
	// Octets are what is written in the place of Value (SetVar).
	Octets []byte `json:"-"`
}

// GetBulkRequest extends SnmpRequest with GETBULK-specific fields.
type GetBulkRequest struct {
	SnmpRequest
	NonRepeaters   int `json:"nonRepeaters"`
	MaxRepetitions int `json:"maxRepetitions"`
}

// TestRequest holds parameters for a single-target connection test.
type TestRequest struct {
	Target    string   `json:"target"`
	Community string   `json:"community"`
	Version   string   `json:"version"`
	Port      int      `json:"port"`
	Timeout   int      `json:"timeout"`
	V3        V3Params `json:"v3"`
}

// DiscoverRequest holds parameters for CIDR network discovery.
type DiscoverRequest struct {
	CIDR      string   `json:"cidr"`
	Community string   `json:"community"`
	Version   string   `json:"version"`
	Port      int      `json:"port"`
	Timeout   int      `json:"timeout"`
	V3        V3Params `json:"v3"`
}

// TrapListenerRequest holds parameters for starting a trap listener.
//
// Users is every SNMPv3 USM user the listener accepts: the default identifiers'
// v3 block when it names a user, then every v3 credential profile. A list,
// because one listener hears every device at once and devices are configured
// with different users.
type TrapListenerRequest struct {
	Port  int        `json:"port"`
	Users []V3Params `json:"users"`
}

// SetMultiRequest writes several varbinds in one PDU, which is what creating
// or destroying a conceptual row takes.
type SetMultiRequest struct {
	SnmpRequest
	Vars []SetVar `json:"vars"`
}
