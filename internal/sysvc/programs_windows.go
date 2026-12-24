//go:build windows

package sysvc

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

const programsName = "programs"

// ProgramsDir is the only folder the service runs programs from.
func ProgramsDir() (string, error) {
	dir, err := DataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, programsName), nil
}

// trustedInstaller owns what Windows installs.
const trustedInstaller = "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"

// mayWrite is every right that lets its holder change what a file holds, put
// another in its place, or give themselves the right to.
const mayWrite = windows.FILE_WRITE_DATA | windows.FILE_APPEND_DATA | windows.FILE_WRITE_EA |
	windows.FILE_WRITE_ATTRIBUTES | windows.DELETE | fileDeleteChild |
	windows.WRITE_DAC | windows.WRITE_OWNER | windows.GENERIC_WRITE | windows.GENERIC_ALL

const fileDeleteChild = 0x40

// checkOnlyAdministrators refuses a program an account that is not an
// administrator could change, or put another in place of: itself, and each
// directory up to the service's own.
func checkOnlyAdministrators(dir, path string) error {
	trusted := map[string]bool{"S-1-5-18": true, "S-1-5-32-544": true, trustedInstaller: true}
	// The service may write in its own directory: it holds what it would gain.
	if sid, err := serviceSID(); err == nil {
		trusted[sid] = true
	}
	top := filepath.Dir(filepath.Clean(dir))
	for p := path; ; p = filepath.Dir(p) {
		fi, err := os.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) && p == path {
			return fmt.Errorf("there is no program at %s", path)
		}
		if err != nil {
			return err
		}
		if fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			return fmt.Errorf("the service does not follow links to a program: %s is one", p)
		}
		who, err := othersWhoMayWrite(p, trusted)
		if err != nil {
			return fmt.Errorf("read who may change %s: %w", p, err)
		}
		if who != "" {
			return fmt.Errorf("the service only runs what administrators alone can change, and %s can change %s: "+
				"copy the program there rather than move it, so that it takes the folder's permissions", who, p)
		}
		if p == top || p == filepath.Dir(p) {
			return nil
		}
	}
}

// othersWhoMayWrite names an account that owns a file or may write to it and is
// not one of the trusted, "" when there is none.
func othersWhoMayWrite(path string, trusted map[string]bool) (string, error) {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return "", err
	}
	return outsider(sd, trusted)
}

func outsider(sd *windows.SECURITY_DESCRIPTOR, trusted map[string]bool) (string, error) {
	owner, _, err := sd.Owner()
	if err != nil {
		return "", err
	}
	if owner == nil || !trusted[owner.String()] {
		return accountName(owner), nil
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return "", err
	}
	if dacl == nil {
		return "anybody", nil // no list at all is everything to everyone
	}
	for i := range uint32(dacl.AceCount) {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			return "", err
		}
		if ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 {
			continue // about what is made below it, which is looked at itself
		}
		switch ace.Header.AceType {
		case windows.ACCESS_ALLOWED_ACE_TYPE:
		case windows.ACCESS_DENIED_ACE_TYPE:
			continue
		default:
			return "an entry of its permissions SnmpLens does not read", nil
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if uint32(ace.Mask)&mayWrite != 0 && !trusted[sid.String()] {
			return accountName(sid), nil
		}
	}
	return "", nil
}

func accountName(sid *windows.SID) string {
	if sid == nil {
		return "an unknown account"
	}
	if name, domain, _, err := sid.LookupAccount(""); err == nil {
		if domain != "" {
			return domain + `\` + name
		}
		return name
	}
	return sid.String()
}

// programsSDDL is the folder's own rules: administrators fill it, the service
// reads and runs what is in it, and nobody else sees it — a script may hold a
// password.
func programsSDDL(serviceSID string) string {
	return fmt.Sprintf("D:PAI(A;OICI;%s;;;SY)(A;OICI;%s;;;BA)(A;OICI;%s;;;%s)", accessFull, accessFull, accessRun, serviceSID)
}

// makeProgramsDir makes the folder, empty, for an administrator to fill.
func makeProgramsDir(serviceSID string) error {
	dir, err := ProgramsDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	return applySDDL(dir, programsSDDL(serviceSID))
}

// removeDataDir deletes the service's directory, all but the programs somebody
// put in it: they are not its data.
func removeDataDir(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	kept := false
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		if e.Name() == programsName {
			kept = os.Remove(p) != nil
			continue
		}
		if err := os.RemoveAll(p); err != nil {
			return err
		}
	}
	if kept {
		return nil
	}
	return os.RemoveAll(dir)
}
