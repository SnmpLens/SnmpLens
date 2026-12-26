package server

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"net"
	"sync/atomic"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/fido"
)

// What a security key is asked, at the door and before what matters. It signs a question the
// server draws each time and the certificate the connection was under (fido.ClientData):
// somebody who stands between a window and its server shows another one, and is given nothing
// the server takes.

// newQuestion is one nobody was asked before.
func newQuestion() []byte {
	q := make([]byte, 32)
	rand.Read(q)
	return q
}

// asksKey is an ask with what a security key takes: to sign the question with one of those a
// has, or to be made one more of them.
func (s *Server) asksKey(ask *team.Ask, a accounts.Account, question []byte) *team.Ask {
	if ask.For != team.AsksFactor && !a.Has(accounts.ByKey) {
		return ask
	}
	ask.Question, ask.Keys = question, a.Keys()
	if ask.For == team.AsksFactor {
		// Which says nothing of them to whoever reads it in the key.
		who := sha256.Sum256([]byte(s.id + "\x00" + a.Name))
		ask.User = who[:]
	}
	return ask
}

// asksFactor asks somebody for one more second factor: an application, by this secret, or a
// key.
func (s *Server) asksFactor(a accounts.Account, secret string) *team.Ask {
	return s.asksKey(&team.Ask{For: team.AsksFactor, Secret: secret, Address: accounts.CodeAddress(secret, s.team.Name(), a.Name)}, a, newQuestion())
}

// adds takes what somebody answered to an ask for a second factor: a code by the secret, or a
// key that was just made. What a key was made for is signed by its maker, whom nobody here
// asks about, so the question is not looked at: whoever is there proved who they are.
func (s *Server) adds(name, secret string, a team.Answer) ([]string, error) {
	if a.Key == nil {
		return s.book.AddCode(name, secret, a.Code, a.Name)
	}
	k, err := fido.Made(*a.Key)
	if err != nil {
		return nil, accounts.ErrWrongKey
	}
	return s.book.AddKey(name, k, a.Name)
}

// --- The certificate a connection was shown ---

// showing is a listener whose connections know which certificate they were shown: the files
// may be replaced while a window is connected.
type showing struct{ net.Listener }

func (l showing) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &shownTo{Conn: c}, nil
}

type shownTo struct {
	net.Conn
	certificate atomic.Pointer[[]byte]
}

// shows is what is shown to a connection, which is told.
func (s *Server) shows(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	is, err := s.shown.get(hello)
	if to, ok := hello.Conn.(*shownTo); ok && err == nil {
		to.certificate.Store(&is.Certificate[0])
	}
	return is, err
}

// certificateOf is the one a connection was shown.
func certificateOf(on net.Conn) []byte {
	t, ok := on.(*tls.Conn)
	if !ok {
		return nil
	}
	to, ok := t.NetConn().(*shownTo)
	if !ok || to.certificate.Load() == nil {
		return nil
	}
	return *to.certificate.Load()
}
