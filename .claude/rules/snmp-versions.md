---
paths:
  - "pkg/snmp/{versions,client,trap,forward,discovery}.go"
  - "internal/engine/versions.go"
  - "internal/app/snmpversions.go"
  - "internal/native/versions.go"
  - "design/snmp-versions.md"
---

# The allowed versions of SNMP (`design/snmp-versions.md`)

- **What sends is refused where the socket is opened**, by `Client.dial` and its like, whoever asks: something new that speaks SNMP goes
  through `pkg/snmp`'s client and needs nothing more. What opens a socket of its own asks `refuseDisabled` itself.
- **A refusal is no silence.** What makes a state of an error asks `snmp.DisabledVersion` first: a device that was not asked is neither
  down nor in alert, on any page and for the agent. In the window an error of a device goes through `whyNot`, never raw.
- **A list of versions is `versionList` or `versionChoice`**, which fade what is off and say why, and begins on `allowed`.
- **Whatever writes the settings whole goes through `neverLooser`**: a version that is off is allowed again in Settings › SNMP alone.
- The supervision has its own copy (`SetDisabledVersions`), told by `followVersions` at each change.
