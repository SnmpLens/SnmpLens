package app

import "SnmpLens/internal/engine"

// Trying the rules is the native window's: these are Lifecycle's, so the
// renderer has no way to send a message of its own making.

// TryRules reads the rules for an alert that did not happen, and gives what
// each makes of it and what would be sent.
func (l *Lifecycle) TryRules(t engine.RuleTrial) (engine.TrialOutcome, error) {
	if l.a.host == nil {
		return engine.TrialOutcome{}, errNoNotifications
	}
	return l.a.host.NotifyTryRules(t)
}

// SendTrial sends that alert to one of the destinations a rule chose, at once
// and marked as a test.
func (l *Lifecycle) SendTrial(t engine.RuleTrial, sinkID string) (engine.ProgramRun, error) {
	if l.a.host == nil {
		return engine.ProgramRun{}, errNoNotifications
	}
	return l.a.host.NotifySendTrial(t, sinkID)
}
