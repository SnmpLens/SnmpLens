package simulator

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"
)

// A machine with two disks, one on a network that may be lost, a service that may stop
// and one process for each of its jobs.
const hostModel = `{
  "kind": "snmplens-simulator-model", "formatVersion": 2, "id": "machine", "name": "Machine", "category": "server",
  "system": { "descr": "machine", "objectId": "1.3.6.1.4.1.32473.1.3" },
  "parameters": [ { "id": "jobs", "name": "Jobs", "min": 1, "max": 5, "default": 3 }, { "id": "cpus", "name": "Processors", "count": 2 } ],
  "controls": [
    { "id": "cpu", "name": "Processors", "level": { "min": 0, "max": 100, "start": 20 } },
    { "id": "memory", "name": "Memory", "level": { "min": 0, "max": 100, "start": 50 } },
    { "id": "disk", "name": "Disk", "level": { "min": 0, "max": 100, "start": 25 } },
    { "id": "san", "name": "Storage network", "states": { "up": 1, "lost": 2 }, "bad": ["lost"], "notify": { "lost": "sanLost" } },
    { "id": "service", "name": "Service", "states": { "running": 1, "stopped": 2 }, "bad": ["stopped"] },
    { "id": "job", "name": "Job {#}", "each": "jobs", "states": { "on": 1, "off": 2 } }
  ],
  "host": {
    "users": 2, "memoryKB": 4000000, "bootDevice": 9, "bootParameters": "root=/dev/sda",
    "processors": [ { "index": "{#+20}", "each": "cpus", "descr": "Processor {#}", "load": "cpu" } ],
    "storage": [
      { "index": 1, "kind": "ram", "descr": "Memory", "unit": 1024, "size": 4000000, "used": "memory" },
      { "index": 2, "descr": "/", "unit": 4096, "size": 1000000, "used": "disk" },
      { "index": 3, "kind": "networkDisk", "descr": "/mnt/shared", "unit": 65536, "size": 50000, "used": 40, "while": "is(san, up)" }
    ],
    "fileSystems": [ { "mount": "/", "storage": 2, "bootable": true }, { "mount": "/mnt/shared", "kind": "nfs", "storage": 3 } ],
    "devices": [ { "index": 9, "kind": "disk", "descr": "sda", "sizeKB": 4000000 } ],
    "processes": [
      { "pid": 1, "name": "init", "memoryKB": 1000 },
      { "pid": 100, "name": "serviced", "path": "/usr/sbin/serviced", "cpu": "cpu / 2", "memoryKB": "memory * 100", "while": "is(service, running)" },
      { "pid": "{#+200}", "each": "jobs", "name": "job", "args": "--number {#}", "cpu": 3, "memoryKB": 500, "while": "is(job, on)" }
    ],
    "software": [ { "name": "machine-1.0", "installed": "2024-02-01" } ]
  },
  "ucd": { "memoryKB": 4000000, "swapKB": 1000000, "memoryUsed": "memory", "swapUsed": 10, "processors": 2, "user": "cpu * 0.75", "system": "cpu * 0.25", "wait": 1,
    "load": ["cpu / 50", "cpu / 60", 0.25], "disks": [ { "path": "/", "device": "/dev/sda", "sizeKB": 4000000, "used": "disk" } ] },
  "objects": [
    { "oid": "1.3.6.1.4.1.32473.9.1.1", "name": "share.1", "type": "OctetString", "value": "shared", "while": "is(san, up)" },
    { "oid": "1.3.6.1.4.1.32473.9.1.2", "name": "share.2", "type": "OctetString", "value": "local" }
  ],
  "notifications": [ { "name": "sanLost", "oid": "1.3.6.1.4.1.32473.0.1", "objects": ["1.3.6.1.4.1.32473.9.1.1"] } ]
}`

func useMachine(t *testing.T, model string) Device {
	t.Helper()
	m, err := ParseCustomModel([]byte(model))
	if err != nil {
		t.Fatal(err)
	}
	useCustomModels(t, m)
	return Device{ID: "machine-1", Name: "machine", Model: m.ID(), Address: "127.0.0.1", Versions: []string{"v2c"}, Community: "public",
		EngineID: mustDeviceEngine(t, m.ID())}
}

// said is what a manager walks under an OID, by what comes after it.
func said(t *testing.T, g *gosnmp.GoSNMP, under string) map[string]any {
	t.Helper()
	out := map[string]any{}
	if err := g.BulkWalk(under, func(v gosnmp.SnmpPDU) error {
		if b, ok := v.Value.([]byte); ok {
			v.Value = string(b)
		}
		out[strings.TrimPrefix(v.Name, under+".")] = v.Value
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

const hr = ".1.3.6.1.2.1.25"

// What a file says once of a machine is one machine in every table that speaks of it.
func TestAMachineIsOneInAllItsTables(t *testing.T) {
	f, g := startStack(t, useMachine(t, hostModel))
	check := func(cpu, memory, disk int) {
		t.Helper()
		areas := said(t, g, hr+".2.3.1")
		for _, w := range []struct {
			at string
			is any
		}{{"3.2", "/"}, {"5.1", 4000000}, {"6.1", 40000 * memory}, {"6.2", 10000 * disk}, {"6.3", 20000}} {
			if areas[w.at] != w.is {
				t.Errorf("hrStorage %s is %v, not %v", w.at, areas[w.at], w.is)
			}
		}
		if loads := said(t, g, hr+".3.3.1.2"); len(loads) != 2 || loads["21"] != cpu || loads["22"] != cpu {
			t.Errorf("the processors are at %v, not %d", loads, cpu)
		}
		mem, disks, stats := said(t, g, ".1.3.6.1.4.1.2021.4"), said(t, g, ".1.3.6.1.4.1.2021.9.1"), said(t, g, ".1.3.6.1.4.1.2021.11")
		if mem["6.0"] != 4000000-40000*memory || mem["4.0"] != 900000 {
			t.Errorf("%v of memory and %v of swap are free", mem["6.0"], mem["4.0"])
		}
		if disks["9.1"] != disk || disks["8.1"] != 40000*disk {
			t.Errorf("the disk is at %v %%, %v KB", disks["9.1"], disks["8.1"])
		}
		if user, system, idle := stats["9.0"].(int), stats["10.0"].(int), stats["11.0"].(int); user+system != cpu || idle != 99-cpu {
			t.Errorf("%d %% for the users, %d for the system and %d idle, of a processor at %d", user, system, idle, cpu)
		}
		if load := said(t, g, ".1.3.6.1.4.1.2021.10.1"); load["3.1"] != fmt.Sprintf("%.2f", float64(cpu)/50) || load["5.1"] != cpu*2 || load["3.3"] != "0.25" {
			t.Errorf("the load is %v, %v in hundredths, and %v", load["3.1"], load["5.1"], load["3.3"])
		}
		system, held := said(t, g, hr+".1"), said(t, g, hr+".5.1.1.2")
		if system["6.0"] != uint(len(held)) || system["5.0"] != uint(2) || held["100"] != 100*memory {
			t.Errorf("%v processes and %v users, for %v", system["6.0"], system["5.0"], held)
		}
	}
	check(20, 50, 25)
	for control, to := range map[string]float64{"cpu": 80, "memory": 90, "disk": 100} {
		if err := f.SetControl("machine-1", control, to); err != nil {
			t.Fatal(err)
		}
	}
	check(80, 90, 100)
}

// A row that is not there is in no answer and in no count, it is said, a notification
// about it still says which it was, and it comes back as it was.
func TestARowGoesAndComesBack(t *testing.T) {
	d := useMachine(t, hostModel)
	f, g := startStack(t, d)
	set := func(control string, to float64) {
		t.Helper()
		if err := f.SetControl(d.ID, control, to); err != nil {
			t.Fatal(err)
		}
	}
	// The service has been given some of a processor by then: its count is no more
	// where it starts, which is where it must not come back to.
	const counted = ".1.3.6.1.2.1.25.5.1.1.1.100"
	count := func() int {
		res, err := g.Get([]string{counted})
		if err != nil {
			t.Fatal(err)
		}
		return res.Variables[0].Value.(int)
	}
	set("cpu", 100)
	for start, until := count(), time.Now().Add(30*time.Second); count() < start+4; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatal("the service is given no processor")
		}
	}
	set("cpu", 20)
	whole := said(t, g, ".1.3.6.1")
	set("san", 2)
	set("service", 2)
	set("job.2", 2)
	less := said(t, g, ".1.3.6.1")
	for at := range whole {
		row := func(prefix, index string) bool {
			return strings.HasPrefix(at, prefix) && strings.HasSuffix(at, "."+index)
		}
		gone := row("2.1.25.2.3.1.", "3") || row("2.1.25.3.8.1.", "2") || row("2.1.25.4.2.1.", "100") || row("2.1.25.5.1.1.", "100") ||
			row("2.1.25.4.2.1.", "202") || row("2.1.25.5.1.1.", "202") || at == "4.1.32473.9.1.1"
		if _, there := less[at]; there == gone {
			t.Errorf("%s: answered %v", at, there)
		}
	}
	if n, was := less["2.1.25.1.6.0"], whole["2.1.25.1.6.0"]; was != uint(5) || n != uint(3) {
		t.Errorf("%v processes, then %v", was, n)
	}
	if res, err := g.Get([]string{".1.3.6.1.4.1.32473.9.1.1"}); err != nil || res.Variables[0].Type != gosnmp.NoSuchInstance && res.Variables[0].Type != gosnmp.NoSuchObject {
		t.Errorf("a GET of what is gone: %+v, %v", res.Variables, err)
	}
	time.Sleep(30 * time.Millisecond)
	for control := range map[string]bool{"san": true, "service": true, "job.2": true} {
		set(control, 1)
	}
	back := said(t, g, ".1.3.6.1")
	if len(back) != len(whole) {
		t.Errorf("%d objects, and %d once all is back", len(whole), len(back))
	}
	// The time a processor gave it goes on from what it was.
	if was, is := whole["2.1.25.5.1.1.1.100"].(int), back["2.1.25.5.1.1.1.100"].(int); is < was || is > was+1000 {
		t.Errorf("the service had %d hundredths of a processor, and has %d", was, is)
	}
	p, err := f.Page(d)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, c := range p.Changes {
		if c.Kind == ChangeGone || c.Kind == ChangeBack {
			kinds = append(kinds, c.Kind+" "+c.Object+" "+c.From+c.To)
			if c.Object == "" {
				t.Errorf("%s has no name", c.OID)
			}
		}
	}
	if len(kinds) != 6 {
		t.Errorf("what is said of the rows: %q", kinds)
	}
	if !slices.ContainsFunc(p.Changes, func(c Change) bool { return c.Kind == ChangeNotification && c.Name == "sanLost" }) {
		t.Errorf("the notification was not sent: %+v", p.Changes)
	}
	if p.Changed {
		t.Error("back as it was, the device is said changed")
	}
}

// Rows alone come and go in a file with no block at all.
func TestARowOfAFileWithoutBlocksGoes(t *testing.T) {
	cut := func(s, from, to string) string {
		i := strings.Index(s, from)
		return s[:i] + s[strings.Index(s, to):]
	}
	d := useMachine(t, cut(hostModel, `  "host": {`, `  "objects": [`))
	f, g := startStack(t, d)
	if err := f.SetControl(d.ID, "san", 2); err != nil {
		t.Fatal(err)
	}
	if rows := said(t, g, ".1.3.6.1.4.1.32473.9.1"); len(rows) != 1 || rows["2"] != "local" {
		t.Errorf("answered: %v", rows)
	}
}

// A printer says what it is doing and what is wrong with it: a bit for each thing, in
// as many octets as the file's own take.
func TestAPrinterSaysWhatIsWrongWithIt(t *testing.T) {
	device := `{ "index": 9, "kind": "disk", "descr": "sda", "sizeKB": 4000000 }`
	with := func(errors string) string {
		return strings.Replace(hostModel, device, `{ "index": 9, "kind": "printer", "descr": "printer", "printer": { "status": "if(over(cpu, 50), 4, 3)", "errors": {`+errors+`} } }`, 1)
	}
	d := useMachine(t, with(`"lowPaper": "under(memory, 20)", "noPaper": "under(memory, 1)", "jammed": "is(san, lost) * 7", "inputTrayEmpty": "under(memory, 1)"`))
	f, g := startStack(t, d)
	check := func(status int, wrong string) {
		t.Helper()
		if got := said(t, g, hr+".3.5.1"); got["1.9"] != status || got["2.9"] != wrong {
			t.Errorf("the printer says %v and %q, not %d and %q", got["1.9"], got["2.9"], status, wrong)
		}
	}
	check(3, "\x00\x00")
	for control, to := range map[string]float64{"cpu": 80, "memory": 0, "san": 2} {
		if err := f.SetControl("machine-1", control, to); err != nil {
			t.Fatal(err)
		}
	}
	// lowPaper(0), noPaper(1) and jammed(5), then inputTrayEmpty(13).
	check(4, "\xc4\x04")
	page, err := f.Page(d)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(page.Changes, func(c Change) bool { return c.Object == "hrPrinterDetectedErrorState.9" && c.To == "c4:04" }) {
		t.Errorf("what is wrong with it is not said to have changed: %+v", page.Changes)
	}
	_, g = startStack(t, useMachine(t, with(`"doorOpen": 1`)))
	check(3, "\x08")
	for from, want := range map[string]string{
		with(`"onFire": 1`):       `not "onFire"`,
		with(`"jammed": "speed"`): "jammed",
		strings.Replace(hostModel, `"sizeKB": 4000000 }`, `"printer": {} }`, 1): "of the kind printer",
	} {
		if _, err := ParseCustomModel([]byte(from)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}

func TestAMachineIsRefusedForWhatIsWrong(t *testing.T) {
	for from, c := range map[string]struct{ to, want string }{
		`"formatVersion": 2`: {`"formatVersion": 1`, `"formatVersion": 2`},
		`"kind": "ram"`:      {`"kind": "rom"`, `not "rom"`},
		`"size": 1000000`:    {`"size": 0`, `"size" is how many times`},
		`"used": 40`:         {`"used": 140`, "0 to 100"},
		`"while": "is(san, up)" }
    ],`: {`"while": "is(lan, up)" }
    ],`, "lan"},
		`"storage": 3 }`:                  {`"storage": 4 }`, "index of one of the areas"},
		`"pid": "{#+200}"`:                {`"pid": "{#+99}"`, "100"},
		`"cpu": 3`:                        {`"cpu": -3`, "0 to 6400"},
		`"installed": "2024-02-01"`:       {`"installed": "February"`, "a day"},
		`"load": ["cpu / 50", "cpu / 60"`: {`"load": ["cpu / 50"`, "the three over"},
		`"sizeKB": 4000000, "used"`:       {`"used"`, `"sizeKB"`},
		`"processors": 2, "user"`:         {`"processors": 0, "user"`, `"processors" 1 to 1024`},
		`"index": "{#+20}"`:               {`"index": 21`, "twice"},
	} {
		if strings.Count(hostModel, from) == 0 {
			t.Fatalf("the model has no %s", from)
		}
		_, err := ParseCustomModel([]byte(strings.Replace(hostModel, from, c.to, 1)))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.to, err)
		}
	}
}
