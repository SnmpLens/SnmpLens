//go:build windows

package sysvc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWhoMayWriteIsReadFromThePermissions(t *testing.T) {
	const service = "S-1-5-80-1-2-3-4-5"
	trusted := map[string]bool{"S-1-5-18": true, "S-1-5-32-544": true, service: true}
	for sddl, refused := range map[string]bool{
		"O:BA" + programsSDDL(service):         false,
		"O:BA" + dirSDDL(service, true):        false,
		"O:SYD:(A;;FA;;;BA)(A;;FR;;;BU)":       false,
		"O:BAD:(A;;FA;;;BA)(A;;0x1200a9;;;WD)": false, // read and execute
		"O:BAD:(A;OICIIO;FA;;;CO)(A;;FA;;;BA)": false, // about what is made below
		"O:BAD:(D;;FW;;;BU)(A;;FA;;;BA)":       false,
		"O:BUD:(A;;FA;;;BA)":                   true, // an owner may change the rules
		"O:BAD:(A;;FA;;;BA)(A;;FW;;;BU)":       true,
		"O:BAD:(A;;FA;;;BA)(A;;0x1301bf;;;AU)": true,
		"O:BAD:(A;;FA;;;BA)(A;;WD;;;BU)":       true, // WRITE_DAC alone
		"O:BAD:(A;;FA;;;BA)(A;;GA;;;WD)":       true,
		"O:BAD:NO_ACCESS_CONTROL":              true,
	} {
		sd, err := windows.SecurityDescriptorFromString(sddl)
		if err != nil {
			t.Fatalf("%s: %v", sddl, err)
		}
		who, err := outsider(sd, trusted)
		if err != nil || (who != "") != refused {
			t.Errorf("%s: %q, %v", sddl, who, err)
		}
	}
}

func TestTheServiceRunsNothingAnAccountMayRewrite(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "SnmpLens", "programs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	mine := filepath.Join(dir, "notify.bat")
	if err := os.WriteFile(mine, []byte("@echo off\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Everybody may write here, whoever the test runs as.
	if err := applySDDL(mine, "D:PAI(A;;FA;;;WD)"); err != nil {
		t.Fatal(err)
	}
	for path, why := range map[string]string{
		mine:                               "can change",
		filepath.Join(dir, "gone.exe"):     "there is no program",
		`C:\Windows\System32\whoami.exe`:   "is not in it",
		dir + `\..\..\notify.bat`:          "is not in it",
		filepath.Join(dir+"2", "same.exe"): "is not in it",
	} {
		if err := checkProgram(dir, path); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %v", path, err)
		}
	}
}

func TestPurgingKeepsThePrograms(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "SnmpLens")
	programs := filepath.Join(dir, programsName)
	for _, d := range []string{programs, filepath.Join(dir, "logs")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(dir, "monitoring.db"), nil, 0o600)
	script := filepath.Join(programs, "notify.bat")
	os.WriteFile(script, nil, 0o600)
	if err := removeDataDir(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(script); err != nil {
		t.Error("the administrator's program went with the service's data")
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Errorf("%d entries are left", len(left))
	}
	os.Remove(script)
	if err := removeDataDir(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("the directory is still there with nothing in it")
	}
}
