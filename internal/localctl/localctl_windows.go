package localctl

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"path/filepath"
	"strings"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

// pipeName is the directory's pipe. Pipes share one namespace whoever makes
// them, so the name is drawn from the account as well as from the directory.
func pipeName(dir string, as Channel, sid string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(sid + "|" + strings.ToLower(abs)))
	name := `\\.\pipe\SnmpLens-` + hex.EncodeToString(sum[:12])
	if as != Engine {
		name += "-" + string(as)
	}
	return name, nil
}

func currentSID() (string, error) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	return u.User.Sid.String(), nil
}

// ownSDDL admits this account and names it the pipe's owner: by default an
// elevated process's objects belong to the Administrators group, and the
// owner is what Dial checks.
func ownSDDL(sid string) string {
	return fmt.Sprintf("O:%sD:P(A;;GA;;;%s)", sid, sid)
}

func listen(dir string, as Channel) (net.Listener, error) {
	sid, err := currentSID()
	if err != nil {
		return nil, err
	}
	name, err := pipeName(dir, as, sid)
	if err != nil {
		return nil, err
	}
	return winio.ListenPipe(name, &winio.PipeConfig{
		SecurityDescriptor: ownSDDL(sid),
		InputBufferSize:    64 << 10,
		OutputBufferSize:   64 << 10,
	})
}

// Dial connects to what answers as such for dir.
func Dial(dir string, as Channel, timeout time.Duration) (net.Conn, error) {
	sid, err := currentSID()
	if err != nil {
		return nil, err
	}
	name, err := pipeName(dir, as, sid)
	if err != nil {
		return nil, err
	}
	c, err := winio.DialPipe(name, &timeout)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, ErrNone
	case errors.Is(err, windows.ERROR_ACCESS_DENIED):
		return nil, ErrNotOurs
	case err != nil:
		return nil, err
	}
	// Anyone may take a free pipe's name first. Its owner cannot be made up:
	// a process names itself or a group it may own for, never another account.
	if owner, err := ownerOf(c); err != nil || owner != sid {
		c.Close()
		return nil, ErrNotOurs
	}
	return c, nil
}

func ownerOf(c net.Conn) (string, error) {
	fd, ok := c.(interface{ Fd() uintptr })
	if !ok {
		return "", errors.New("not a pipe")
	}
	sd, err := windows.GetSecurityInfo(windows.Handle(fd.Fd()), windows.SE_KERNEL_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return "", err
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return "", err
	}
	if owner == nil {
		return "", errors.New("the pipe has no owner")
	}
	return owner.String(), nil
}
