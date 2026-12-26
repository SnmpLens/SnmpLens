package team

// Curve is the newest readings of one object of one device, oldest first, each
// thing said of them in a list of its own: a tenth of what a row for each of them
// would be.
type Curve struct {
	OID    string     `json:"oid"`
	Target string     `json:"target"`
	Type   string     `json:"type,omitempty"`
	AtMs   []int64    `json:"at"`
	Value  []*float64 `json:"v"`
	// Delta and Rate are nil when no reading has any.
	Delta  []*float64 `json:"d,omitempty"`
	Rate   []*float64 `json:"r,omitempty"`
	TookMs []int      `json:"ms"`
	// Errors are why a reading has no value, by its place.
	Errors map[int]string `json:"e,omitempty"`
}

// SessionCurves are one session's.
type SessionCurves struct {
	ID     string  `json:"id"`
	Curves []Curve `json:"curves"`
}

// Reading is one of a curve's.
type Reading struct {
	AtMs               int64
	Value, Delta, Rate *float64
	TookMs             int
	Error, Type        string
}

// Add puts a reading at the end.
func (c *Curve) Add(r Reading) {
	n := len(c.AtMs)
	if r.Type != "" {
		c.Type = r.Type
	}
	c.AtMs, c.Value, c.TookMs = append(c.AtMs, r.AtMs), append(c.Value, r.Value), append(c.TookMs, r.TookMs)
	c.Delta, c.Rate = sparse(c.Delta, n, r.Delta), sparse(c.Rate, n, r.Rate)
	if r.Error != "" {
		if c.Errors == nil {
			c.Errors = map[int]string{}
		}
		c.Errors[n] = r.Error
	}
}

// sparse adds v to a list that holds nothing until something is worth holding.
func sparse(list []*float64, n int, v *float64) []*float64 {
	if list == nil {
		if v == nil {
			return nil
		}
		list = make([]*float64, n, 2*n+1)
	}
	return append(list, v)
}

// Readings are all of them, in order. A list the other side made too short is
// read as if it said nothing more.
func (c Curve) Readings() []Reading {
	at := func(list []*float64, i int) *float64 {
		if i < len(list) {
			return list[i]
		}
		return nil
	}
	out := make([]Reading, len(c.AtMs))
	for i := range out {
		out[i] = Reading{AtMs: c.AtMs[i], Value: at(c.Value, i), Delta: at(c.Delta, i), Rate: at(c.Rate, i), Error: c.Errors[i], Type: c.Type}
		if i < len(c.TookMs) {
			out[i].TookMs = c.TookMs[i]
		}
	}
	return out
}
