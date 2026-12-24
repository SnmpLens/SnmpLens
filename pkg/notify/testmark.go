package notify

import (
	"errors"
	"html"
	"maps"
	"strings"

	"SnmpLens/pkg/events"
)

// A message sent to try a rule or a destination reads like the alert it stands
// for, or it would try nothing, and must not be taken for one: not by who is on
// call, not by the program that opens a ticket, not by the manager that keeps a
// list of what is down. So everything sent of an event marked Test says so, in
// what a person reads and in what a program does.

// TestMark is what a test says of itself, first, wherever a person reads it.
const TestMark = "[TEST]"

// testNotice is the first line of a test's mail.
const testNotice = "Sent by hand from SnmpLens to try a rule or a destination: nothing happened."

// ErrNoTestMark is a template a test cannot be sent through.
var ErrNoTestMark = errors.New("this template shows neither {{summary}} nor {{test}}, " +
	"so nobody could tell the test from an alert: write {{test}} somewhere in it")

// AsTest is the event a test sends, under an ID of its own. The keys a receiver
// follows an incident by are its own too: with the real ones, the test of an
// end would close the incident that is open.
func AsTest(e events.Event, id string) events.Event {
	e.Test, e.ID, e.Seq = true, id, 0
	e.Summary = marked(e.Summary)
	if e.CorrID != "" {
		e.CorrID = "test-" + e.CorrID
	}
	if e.DedupKey != "" {
		e.DedupKey = "test|" + e.DedupKey
	}
	e.Params = maps.Clone(e.Params)
	return e
}

// marked puts the mark first, once.
func marked(s string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, TestMark+" ", ""), TestMark, "")
	return strings.TrimSpace(TestMark + " " + strings.TrimSpace(s))
}

// RenderTest writes a test for a destination as RenderFor writes an alert, with
// the mark where whoever receives it reads first. A webhook whose template is
// the whole request has no such place of ours: the template must show the mark
// itself, and one that does not is refused rather than sent.
func RenderTest(cfg SinkConfig, e events.Event) (subject, body string, err error) {
	subject, body = RenderFor(cfg, e)
	switch {
	case wholeRequest(cfg):
		if !strings.Contains(body, cfg.Webhook.escapeFor()(TestMark)) {
			err = ErrNoTestMark
		}
		return subject, body, err
	case htmlMail(cfg):
		banner := `<p style="margin:0 0 12px;padding:8px 12px;border:1px solid #9a6700;color:#9a6700;background:#fff8c5;font:14px/1.5 sans-serif"><strong>` +
			TestMark + `</strong> ` + html.EscapeString(testNotice) + "</p>\n"
		at := afterBodyTag(body)
		body = body[:at] + banner + body[at:]
	case cfg.Kind == SinkEmail:
		body = TestMark + " " + testNotice + "\n\n" + body
	case !strings.HasPrefix(body, TestMark):
		body = TestMark + " " + body
	}
	return marked(subject), body, nil
}

// afterBodyTag is where the text of an HTML document begins: past its <body>,
// or at once in a fragment, which is what most templates are.
func afterBodyTag(doc string) int {
	at := strings.Index(strings.ToLower(doc), "<body")
	if at < 0 {
		return 0
	}
	end := strings.IndexByte(doc[at:], '>')
	if end < 0 {
		return 0
	}
	return at + end + 1
}
