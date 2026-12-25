# The VPN view

Asked for in #374: the IPsec tunnels of firewalls and routers, as SNMP gives them. *Network → VPN*, on the model of the
Routes view: the devices chosen, read when asked, kept nowhere, nothing written to a device.

## What is read

No standard MIB lists a device's tunnels (RFC 4807's IPSEC-SPD-MIB is about its policies), so each make is read from its own
(`pkg/vpn/sources.go`):

| Make | MIB | Rows |
| --- | --- | --- |
| Cisco (IOS, ASA) | CISCO-IPSEC-FLOW-MONITOR-MIB | IKE SAs, IPsec tunnels, their networks, their SAs |
| FortiGate | FORTINET-FORTIGATE-MIB | tunnels (`fgVpn2TunTable`, else `fgVpnTunTable`) and dial-up tunnels |

A device is asked which of the two it has by one GETNEXT for each, and only the tables it has are read. The newer FortiGate
table holds the same tunnels as the older one, which is left alone as soon as the newer gave a row.

## What is shown

- **A row under the one it belongs to**: an IKE SA, its tunnels, their SAs. A tunnel whose IKE SA has gone is on its own
  and says so: it goes on until its own keys end.
- **The other end by its name** when its address is one of another device read here.
- **An address looked for** leaves the tunnels whose networks hold it, or that end at it. One for 0.0.0.0/0 takes what is
  routed into it, which the Routes view says.
- **Details** of the row open, then of what it belongs to.
- **CSV** of the rows shown, in the order shown.

## Each value under what it is about

The MIBs do not give everything for everything, and a view that filled the gaps would be believed:

- **An SA** has a direction, an SPI, a protocol and a status. Its algorithms, counters and age are its TUNNEL's, both ways
  and all its SAs together, so they are shown under the tunnel's name and never beside the SPI.
- **What the device does not give is named**, or an empty line would read as zero.
- **A Cisco lists a tunnel while it is up**, and one that is down is not there: this is said, since an empty list would
  read as "all is well". A FortiGate lists those that are down.
- **A number the MIB has no name for is shown alone.** The published copies of Cisco's MIB name DES and 3DES, MD5 and
  SHA, and the Diffie-Hellman groups 1 and 2; devices send others. Guessing which AES a 6 is would be inventing it.
- **No key and no pre-shared secret** is in any of these tables.

## What it was tried on

- Every column number was compared with the vendors' MIB files.
- Recordings of real devices published by LibreNMS were read: an ASA 9.12, and FortiGates from FortiOS 5.4 to 7.x, up to 77
  tunnels.
- No recording has Cisco's tables of networks and SPIs, nor a FortiGate's dial-up tunnels: those were checked against the
  MIBs and against the simulated ISR 4331 and FortiGate 60F, which hold the two ends of one tunnel.
- Not tried on a device at hand.

## On the map

*Topology → Layers → VPN tunnels* draws them between the devices: `map-layers.md`.

## Later

- SSL VPN sessions, and other makes: Juniper, HPE, Huawei, Stormshield, each with a MIB of its own.
- A tunnel's state and traffic over time, and an alert when it goes: a Cisco tunnel's row has another index each time it
  comes back, so a session cannot simply poll it.
