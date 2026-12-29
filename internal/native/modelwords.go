package native

import (
	"slices"

	"SnmpLens/internal/native/i18n"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

// The models SnmpLens brings are written in English, as the file of anybody is written in
// their language. What theirs say is said in the window's: their names, the titles of what
// they show and the words of the states. A word of somebody else's file is left as it is.

// modelNames are the models by file, with the name each has there.
var modelNames = map[string]struct{ name, key string }{
	"availability.json":              {"Availability", "native.model.availability"},
	"switch.json":                    {"Switch", "native.model.switch"},
	"router.json":                    {"Router", "native.model.router"},
	"server.json":                    {"Server", "native.model.server"},
	"nas-synology.json":              {"NAS (Synology)", "native.model.nasSynology"},
	"access-point-unifi.json":        {"Access point (UniFi)", "native.model.accessPointUnifi"},
	"firewall-fortigate.json":        {"Firewall (FortiGate)", "native.model.firewallFortigate"},
	"printer.json":                   {"Printer", "native.model.printer"},
	"pdu-apc.json":                   {"Rack PDU (APC)", "native.model.pduApc"},
	"hardware-dell.json":             {"Hardware (Dell iDRAC)", "native.model.hardwareDell"},
	"hardware-hpe.json":              {"Hardware (HPE iLO)", "native.model.hardwareHpe"},
	"ups.json":                       {"UPS (RFC 1628)", "native.model.ups"},
	"ups-apc.json":                   {"UPS (APC)", "native.model.upsApc"},
	"sensors.json":                   {"Environment probe", "native.model.sensors"},
	"poe.json":                       {"Power of the ports (PoE)", "native.model.poe"},
	"port-detail.json":               {"Traffic of the ports, in detail", "native.model.portDetail"},
	"firewall-paloalto.json":         {"Firewall (Palo Alto)", "native.model.firewallPaloAlto"},
	"wireless-controller-cisco.json": {"Wireless controller (Cisco)", "native.model.wirelessControllerCisco"},
	"nas-qnap.json":                  {"NAS (QNAP)", "native.model.nasQnap"},
	"virtual-host.json":              {"Virtualisation host (VMware ESXi)", "native.model.virtualHost"},
	"firewall-pf.json":               {"Firewall (pfSense, pf)", "native.model.firewallPf"},
	"switch-nexus.json":              {"Datacentre switch (Cisco Nexus)", "native.model.switchNexus"},
	"switch-brocade.json":            {"Fibre Channel switch (Brocade)", "native.model.switchBrocade"},
	"load-balancer-f5.json":          {"Load balancer (F5 BIG-IP)", "native.model.loadBalancerF5"},
	"nas-truenas.json":               {"NAS (TrueNAS)", "native.model.nasTruenas"},
	"camera-axis.json":               {"Camera (Axis)", "native.model.cameraAxis"},
	"poe-tplink.json":                {"Power of the ports (TP-Link)", "native.model.poeTplink"},
	"time-server-meinberg.json":      {"Time server (Meinberg)", "native.model.timeServerMeinberg"},
}

// exampleNames are those of the simpler ones to learn from, whose titles are left in the
// words of their files.
var exampleNames = map[string]struct{ name, key string }{
	"disk-space.json":     {"Disk space", "native.model.diskSpace"},
	"port-traffic.json":   {"Port traffic", "native.model.portTraffic"},
	"host-resources.json": {"Server (HOST-RESOURCES-MIB)", "native.model.hostResources"},
	"switch-drawing.json": {"Switch drawing (24 ports)", "native.model.switchDrawing"},
	"switch-ports.json":   {"Switch ports", "native.model.switchPorts"},
	"widget-tour.json":    {"Tour of the widgets (Linux server)", "native.model.widgetTour"},
}

// modelWords are the titles and the states of the models.
var modelWords = map[string]string{
	"Availability":                       "native.word.availability",
	"BGP neighbours":                     "native.word.bgpNeighbours",
	"OSPF neighbours":                    "native.word.ospfNeighbours",
	"Battery":                            "native.word.battery",
	"Battery to replace":                 "native.word.batteryToReplace",
	"Battery trend":                      "native.word.batteryTrend",
	"Channel use":                        "native.word.channelUse",
	"Charge remaining":                   "native.word.chargeRemaining",
	"Disk state":                         "native.word.diskState",
	"Disk temperature":                   "native.word.diskTemperature",
	"Disks":                              "native.word.disks",
	"Dropped on receipt":                 "native.word.droppedOnReceipt",
	"Dropped on sending":                 "native.word.droppedOnSending",
	"Errors":                             "native.word.errors",
	"Fans":                               "native.word.fans",
	"Humidity":                           "native.word.humidity",
	"Inbound errors":                     "native.word.inboundErrors",
	"Inbound use":                        "native.word.inboundUse",
	"Outbound use":                       "native.word.outboundUse",
	"Interfaces":                         "native.word.interfaces",
	"Load":                               "native.word.load",
	"Load over a day":                    "native.word.loadOverADay",
	"Memory":                             "native.word.memory",
	"Overall health":                     "native.word.overallHealth",
	"Pages printed":                      "native.word.pagesPrinted",
	"Paper":                              "native.word.paper",
	"Phases":                             "native.word.phases",
	"Ports":                              "native.word.ports",
	"Power":                              "native.word.power",
	"Power supplies":                     "native.word.powerSupplies",
	"Power supply":                       "native.word.powerSupply",
	"Printer":                            "native.word.printer",
	"Processor":                          "native.word.processor",
	"Processor fan":                      "native.word.processorFan",
	"Received":                           "native.word.received",
	"Running on":                         "native.word.runningOn",
	"Sensors":                            "native.word.sensors",
	"Sent":                               "native.word.sent",
	"Sessions":                           "native.word.sessions",
	"Space":                              "native.word.space",
	"Speed":                              "native.word.speed",
	"State":                              "native.word.state",
	"Stations":                           "native.word.stations",
	"Supplies":                           "native.word.supplies",
	"System":                             "native.word.system",
	"System fan":                         "native.word.systemFan",
	"Temperature":                        "native.word.temperature",
	"Time on battery":                    "native.word.timeOnBattery",
	"Time remaining":                     "native.word.timeRemaining",
	"VPN tunnels":                        "native.word.vpnTunnels",
	"Volumes":                            "native.word.volumes",
	"Stack members":                      "native.word.stackMembers",
	"Stack ring":                         "native.word.stackRing",
	"Red alarms":                         "native.word.redAlarms",
	"Yellow alarms":                      "native.word.yellowAlarms",
	"Both act as primary":                "native.word.bothActAsPrimary",
	"Role in the pair":                   "native.word.roleInThePair",
	"Peer heard":                         "native.word.peerHeard",
	"vPC":                                "native.word.vpc",
	"Configuration of the vPCs":          "native.word.configurationOfTheVpcs",
	"Light received and sent":            "native.word.lightReceivedAndSent",
	"Modules and power supplies":         "native.word.modulesAndPowerSupplies",
	"Switch":                             "native.word.switch",
	"Links to the other switches":        "native.word.linksToTheOtherSwitches",
	"Time spent waiting for credits":     "native.word.waitingForCredits",
	"Damaged frames received":            "native.word.damagedFrames",
	"Frames thrown away":                 "native.word.framesThrownAway",
	"Configuration of the pair":          "native.word.configurationOfThePair",
	"Connections":                        "native.word.connections",
	"New connections":                    "native.word.newConnections",
	"Virtual servers":                    "native.word.virtualServers",
	"Pools":                              "native.word.pools",
	"Connections of each virtual server": "native.word.connectionsOfEachVirtualServer",
	"Servers of the pools":               "native.word.serversOfThePools",
	"Read from memory":                   "native.word.readFromMemory",
	"Read by each pool":                  "native.word.readByEachPool",
	"Written by each pool":               "native.word.writtenByEachPool",
	"Image":                              "native.word.image",
	"Sound":                              "native.word.sound",
	"Casing":                             "native.word.casing",
	"Memory card":                        "native.word.memoryCard",
	"Temperature state":                  "native.word.temperatureState",
	"primary, acting as secondary":       "native.word.is.primaryActingAsSecondary",
	"primary":                            "native.word.is.primary",
	"secondary, acting as primary":       "native.word.is.secondaryActingAsPrimary",
	"secondary":                          "native.word.is.secondary",
	"wrong domain":                       "native.word.is.wrongDomain",
	"suspended":                          "native.word.is.suspended",
	"badly configured":                   "native.word.is.badlyConfigured",
	"through the peer":                   "native.word.is.throughThePeer",
	"same":                               "native.word.is.same",
	"different":                          "native.word.is.different",
	"not checked":                        "native.word.is.notChecked",
	"not enough power":                   "native.word.is.notEnoughPower",
	"no mains":                           "native.word.is.noMains",
	"off, too hot":                       "native.word.is.offTooHot",
	"off, no fan":                        "native.word.is.offNoFan",
	"on, a fan failed":                   "native.word.is.onAFanFailed",
	"not enough cooling":                 "native.word.is.notEnoughCooling",
	"on, no power for the ports":         "native.word.is.onNoPowerForThePorts",
	"online":                             "native.word.is.online",
	"offline":                            "native.word.is.offline",
	"too low":                            "native.word.is.tooLow",
	"too high":                           "native.word.is.tooHigh",
	"forced offline":                     "native.word.is.forcedOffline",
	"changes to send":                    "native.word.is.changesToSend",
	"in sync":                            "native.word.is.inSync",
	"Satellite receiver":                 "native.word.satelliteReceiver",
	"Satellites received":                "native.word.satellitesReceived",
	"Requests":                           "native.word.requests",
	"PTP accuracy":                       "native.word.ptpAccuracy",
	"PTP clock":                          "native.word.ptpClock",
	"Network ports":                      "native.word.networkPorts",
	"looking for satellites":             "native.word.is.lookingForSatellites",
	"antenna disconnected":               "native.word.is.antennaDisconnected",
	"antenna short-circuited":            "native.word.is.antennaShortCircuited",
	"not synchronised":                   "native.word.is.notInSync",
	"synchronised":                       "native.word.is.synchronised",
	"on its oscillator":                  "native.word.is.onItsOscillator",
	"more than 10 s":                     "native.word.is.moreThan10s",
	"sync failed":                        "native.word.is.syncFailed",
	"disconnected":                       "native.word.is.disconnected",
	"alone":                              "native.word.is.alone",
	"never synced":                       "native.word.is.neverSynced",
	"partly in sync":                     "native.word.is.partlyInSync",
	"available":                          "native.word.is.available",
	"at its limit":                       "native.word.is.atItsLimit",
	"lost":                               "native.word.is.lost",
	"closed":                             "native.word.is.closed",
	"out of bounds":                      "native.word.is.outOfBounds",
	"short circuit":                      "native.word.is.shortCircuit",
	"not standard":                       "native.word.is.notStandard",
	"not supported":                      "native.word.is.notSupported",
	"wrong airflow":                      "native.word.is.wrongAirflow",
	"not redundant":                      "native.word.is.notRedundant",
	"mixed inputs":                       "native.word.is.mixedInputs",
	"voltage too high":                   "native.word.is.voltageTooHigh",
	"voltage too low":                    "native.word.is.voltageTooLow",
	"Power used":                         "native.word.powerUsed",
	"Power given":                        "native.word.powerGiven",
	"Power of each port":                 "native.word.powerOfEachPort",
	"Management processor":               "native.word.managementProcessor",
	"Data processor":                     "native.word.dataProcessor",
	"Sessions in use":                    "native.word.sessionsInUse",
	"New sessions":                       "native.word.newSessions",
	"VPN users":                          "native.word.vpnUsers",
	"VPN users allowed":                  "native.word.vpnUsersAllowed",
	"Memory and disks":                   "native.word.memoryAndDisks",
	"Fans and power supplies":            "native.word.fansAndPowerSupplies",
	"disabled":                           "native.word.is.disabled",
	"enabled":                            "native.word.is.enabled",
	"Access points joined":               "native.word.accessPointsJoined",
	"Clients of each network":            "native.word.clientsOfEachNetwork",
	"RADIUS requests unanswered":         "native.word.radiusUnanswered",
	"Access points":                      "native.word.accessPoints",
	"joined":                             "native.word.is.joined",
	"leaving":                            "native.word.is.leaving",
	"downloading":                        "native.word.is.downloading",
	"Channel use, 5 GHz":                 "native.word.channelUse5",
	"Channel use, 2.4 GHz":               "native.word.channelUse24",
	"Clients of each access point":       "native.word.clientsOfEachAccessPoint",
	"Storage pools":                      "native.word.storagePools",
	"not ready":                          "native.word.is.notReady",
	"no disk":                            "native.word.is.noDisk",
	"read or write error":                "native.word.is.readOrWriteError",
	"S.M.A.R.T.":                         "native.word.smart",
	"good":                               "native.word.is.good",
	"abnormal":                           "native.word.is.abnormal",
	"Datastores":                         "native.word.datastores",
	"Hardware":                           "native.word.hardware",
	"Part":                               "native.word.part",
	"Storage adapters":                   "native.word.storageAdapters",
	"Uplinks":                            "native.word.uplinks",
	"Events":                             "native.word.events",
	"Packet filter":                      "native.word.packetFilter",
	"States in use":                      "native.word.statesInUse",
	"States":                             "native.word.states",
	"Packets blocked":                    "native.word.packetsBlocked",
	"marginal":                           "native.word.is.marginal",
	"fan":                                "native.word.is.fan",
	"temperature sensor":                 "native.word.is.temperatureSensor",
	"RAID controller":                    "native.word.is.raidController",
	"system battery":                     "native.word.is.systemBattery",
	"voltage":                            "native.word.is.voltage",
	"filtering":                          "native.word.is.filtering",
	"switched off":                       "native.word.is.switchedOff",
	"absent":                             "native.word.is.absent",
	"running":                            "native.word.is.running",
	"ready":                              "native.word.is.ready",
	"restarting":                         "native.word.is.restarting",
	"running at full speed":              "native.word.is.runningAtFullSpeed",
	"standby":                            "native.word.is.standby",
	"waiting":                            "native.word.is.waiting",
	"starting":                           "native.word.is.starting",
	"added":                              "native.word.is.added",
	"SDM template mismatch":              "native.word.is.sdmTemplateMismatch",
	"version mismatch":                   "native.word.is.versionMismatch",
	"feature mismatch":                   "native.word.is.featureMismatch",
	"new master starting":                "native.word.is.newMasterStarting",
	"provisioned":                        "native.word.is.provisioned",
	"invalid":                            "native.word.is.invalid",
	"removed":                            "native.word.is.removed",
	"redundant":                          "native.word.is.redundant",
	"open":                               "native.word.is.open",
	"on":                                 "native.word.is.on",
	"nothing to power":                   "native.word.is.nothingToPower",
	"gives power":                        "native.word.is.givesPower",
	"fault":                              "native.word.is.fault",
	"active":                             "native.word.is.active",
	"assembling":                         "native.word.is.assembling",
	"battery":                            "native.word.is.battery",
	"booster":                            "native.word.is.booster",
	"reducer":                            "native.word.is.reducer",
	"bypass":                             "native.word.is.bypass",
	"bypass after a failure":             "native.word.is.bypassAfterAFailure",
	"cancelling":                         "native.word.is.cancelling",
	"checking parity":                    "native.word.is.checkingParity",
	"converting to a pool":               "native.word.is.convertingToAPool",
	"crashed":                            "native.word.is.crashed",
	"creating":                           "native.word.is.creating",
	"critical":                           "native.word.is.critical",
	"critical, high":                     "native.word.is.criticalHigh",
	"critical, low":                      "native.word.is.criticalLow",
	"asleep":                             "native.word.is.asleep",
	"degraded":                           "native.word.is.degraded",
	"deleting":                           "native.word.is.deleting",
	"depleted":                           "native.word.is.depleted",
	"deploying":                          "native.word.is.deploying",
	"undeploying":                        "native.word.is.undeploying",
	"dormant":                            "native.word.is.dormant",
	"down":                               "native.word.is.down",
	"expanding":                          "native.word.is.expanding",
	"expansion unfinished":               "native.word.is.expansionUnfinished",
	"failed":                             "native.word.is.failed",
	"faulty":                             "native.word.is.faulty",
	"idle":                               "native.word.is.idle",
	"initialised":                        "native.word.is.initialised",
	"not initialised":                    "native.word.is.notInitialised",
	"loading":                            "native.word.is.loading",
	"low":                                "native.word.is.low",
	"lower layer down":                   "native.word.is.lowerLayerDown",
	"mains":                              "native.word.is.mains",
	"migrating":                          "native.word.is.migrating",
	"migrating to SHR-2":                 "native.word.is.migratingToShr2",
	"mounting the cache":                 "native.word.is.mountingTheCache",
	"unmounting the cache":               "native.word.is.unmountingTheCache",
	"near overload":                      "native.word.is.nearOverload",
	"overload":                           "native.word.is.overload",
	"no":                                 "native.word.is.no",
	"yes":                                "native.word.is.yes",
	"none":                               "native.word.is.none",
	"normal":                             "native.word.is.normal",
	"not functioning":                    "native.word.is.notFunctioning",
	"not present":                        "native.word.is.notPresent",
	"not recoverable":                    "native.word.is.notRecoverable",
	"not recoverable, high":              "native.word.is.notRecoverableHigh",
	"not recoverable, low":               "native.word.is.notRecoverableLow",
	"off":                                "native.word.is.off",
	"ok":                                 "native.word.is.ok",
	"other":                              "native.word.is.other",
	"printing":                           "native.word.is.printing",
	"rebooting":                          "native.word.is.rebooting",
	"repairing":                          "native.word.is.repairing",
	"scrubbing":                          "native.word.is.scrubbing",
	"shut down":                          "native.word.is.shutDown",
	"sleeping":                           "native.word.is.sleeping",
	"syncing":                            "native.word.is.syncing",
	"system partition failed":            "native.word.is.systemPartitionFailed",
	"testing":                            "native.word.is.testing",
	"unavailable":                        "native.word.is.unavailable",
	"unknown":                            "native.word.is.unknown",
	"up":                                 "native.word.is.up",
	"warming up":                         "native.word.is.warmingUp",
	"warning":                            "native.word.is.warning",
	"warning, high":                      "native.word.is.warningHigh",
	"warning, low":                       "native.word.is.warningLow",
	"Storage":                            "native.word.storage",
	"Place":                              "native.word.place",
	"Limit":                              "native.word.limit",
	"system":                             "native.word.is.system",
	"system board":                       "native.word.is.systemBoard",
	"I/O board":                          "native.word.is.ioBoard",
	"processor":                          "native.word.is.processor",
	"memory":                             "native.word.is.memory",
	"storage":                            "native.word.is.storage",
	"removable media":                    "native.word.is.removableMedia",
	"power supply":                       "native.word.is.powerSupply",
	"air intake":                         "native.word.is.airIntake",
	"chassis":                            "native.word.is.chassis",
	"bridge card":                        "native.word.is.bridgeCard",
	"failure foreseen":                   "native.word.is.failureForeseen",
	"erasing":                            "native.word.is.erasing",
	"erased":                             "native.word.is.erased",
	"erasing soon":                       "native.word.is.erasingSoon",
	"worn out":                           "native.word.is.wornOut",
	"not genuine":                        "native.word.is.notGenuine",
	"not configured":                     "native.word.is.notConfigured",
	"without a disk":                     "native.word.is.withoutADisk",
	"ready to rebuild":                   "native.word.is.readyToRebuild",
	"rebuilding":                         "native.word.is.rebuilding",
	"too hot":                            "native.word.is.tooHot",
	"stopped":                            "native.word.is.stopped",
}

// presetNamed is what a model is called.
func (u *ui) presetNamed(file, name string) string {
	return cmpOr(localName(u.tr, file, name), file)
}

// localName is the name of a model in the window's language: of one SnmpLens brings that
// has kept its name.
func localName(tr *i18n.Catalog, file, name string) string {
	m, ok := modelNames[file]
	if !ok {
		m, ok = exampleNames[file]
	}
	if ok && (name == "" || name == m.name) {
		return tr.T(m.key)
	}
	return name
}

func presetName(u *ui, p preset.Info) string { return u.presetNamed(p.File, p.Name) }

// modelWord is a title or a state of a model, in the window's language.
func modelWord(tr *i18n.Catalog, word string) string {
	if key := modelWords[word]; key != "" {
		return tr.T(key)
	}
	return word
}

func (u *ui) word(word string) string { return modelWord(u.tr, word) }

// localBoards are the dashboards the models draw, said in the window's language. One that
// was arranged since is in the words it was left in.
type localBoards struct {
	locale string
	of     map[*storage.SessionPreset]*storage.SessionPreset
}

func (l *localBoards) say(tr *i18n.Catalog, s storage.Session) storage.Session {
	p := s.Preset
	_, ours := modelNames[p.File]
	_, example := exampleNames[p.File]
	if !ours && !example || p.Arranged() {
		return s
	}
	if l.of == nil || l.locale != tr.Locale() || len(l.of) > 4000 {
		l.of, l.locale = map[*storage.SessionPreset]*storage.SessionPreset{}, tr.Locale()
	}
	if is := l.of[p]; is != nil {
		s.Preset = is
		return s
	}
	is := *p
	is.Name = localName(tr, p.File, p.Name)
	l.of[p], s.Preset = &is, &is
	if example {
		return s
	}
	is.Widgets = slices.Clone(p.Widgets)
	for i := range is.Widgets {
		w := &is.Widgets[i]
		w.Title = modelWord(tr, w.Title)
		w.Labels, w.States = localStates(tr, w.Labels, w.States)
		if len(w.OIDLabels) > 0 {
			labels := make(map[string]string, len(w.OIDLabels))
			for oid, label := range w.OIDLabels {
				labels[oid] = modelWord(tr, label)
			}
			w.OIDLabels = labels
		}
		w.Columns = slices.Clone(w.Columns)
		for c := range w.Columns {
			col := &w.Columns[c]
			col.Name = modelWord(tr, col.Name)
			col.Labels, col.States = localStates(tr, col.Labels, col.States)
		}
	}
	return s
}

// localStates are states in the window's language, in the colours their words gave them.
func localStates(tr *i18n.Catalog, labels, states map[string]string) (words, colours map[string]string) {
	if len(labels) == 0 {
		return labels, states
	}
	words, colours = make(map[string]string, len(labels)), make(map[string]string, len(labels))
	for value, word := range labels {
		words[value] = modelWord(tr, word)
		if colours[value] = states[value]; colours[value] == "" {
			colours[value] = stateNamed(wordKind(word))
		}
		if colours[value] == "" {
			delete(colours, value)
		}
	}
	return words, colours
}

func stateNamed(kind kit.State) string {
	for name, k := range stateKinds {
		if k == kind {
			return name
		}
	}
	return ""
}
