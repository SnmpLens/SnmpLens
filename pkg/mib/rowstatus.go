package mib

// RowStatusColumn reports whether instance lies in a column whose SYNTAX is
// RowStatus in a loaded MIB, and that column's OID: what a simulated agent
// needs to create and destroy rows as RFC 2579 has an agent do, without a MIB
// of its own.
func (s *Service) RowStatusColumn(instance string) (string, bool) {
	return gomibRowStatusColumn(loaded().mib, instance)
}
