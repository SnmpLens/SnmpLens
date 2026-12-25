# A whole simulated network

The simulator made devices one by one. That is a bench, for trying an operation or a preset; it is not what a map with
its networks, a target list, a discovery or a storm of alerts is tried on, which need a hundred devices that agree with
each other. *Simulator → Generate a network…* makes them at once, cabled, started and among the targets.

It is the native window's. The classic one lists the devices like any others.

## What is made

- **10 to 500 devices on 1 to 12 sites**, each site a city. Every site has a router and a core switch, the head
  office's a firewall; a site with more devices than its core has ports for gets access switches, some of them behind
  another. The other sites' routers are cabled to the head office's core. The rest is access points, telephones,
  servers, printers, UPSs, probes and storage, in the proportions of an office.
- **Ordinary devices and ordinary cables.** Each can be opened, changed, stopped, unplugged or given faults like one
  made by hand. A device duplicated is not of the network.
- **Subnets of its own at every site**: 10.S.V.0/24 for the VLAN V, routed by the site's core. Two networks never share
  one, nor an address of this machine, so that both can be on one map.
- **Some devices say nothing to their neighbours**, when asked: printers, UPSs, probes and storage without LLDP or CDP.
  They are in the switches' MAC tables, which is where the map finds them.
- **Breakdowns**, when asked: one device in ten stops answering for 90 to 180 seconds every 15 to 45 minutes. It is a
  fault like the others (`outageSec`, `outageEverySec`), so any simulated device can be given one.
- **Sites joined by a VPN**, when asked: IPsec tunnels between the head office's firewall and the routers of two sites in
  three, one of the two reached by nothing else. Both ends say the same of a tunnel, and the routing tables go through it.
  With the breakdowns, one of them is down. The map opens with its VPN layer on (`map-layers.md`).
- **Notifications**, when asked: about one every 20 seconds for the whole network whatever its size, to the port the
  Traps tab listens on. One a device a minute would be five hundred.

## Where they answer

On loopback, as every simulated device does. Linux and Windows answer on the whole of 127.0.0.0/8, so each device has
an address: 127.20.site.n, port 1161 on Linux, where a port below 1024 needs a right, and 161 on Windows. macOS answers
on 127.0.0.1 alone, and there each has a port. There a neighbour cannot be followed: LLDP gives an address and no port.

## Its targets

A group and a credential profile named after the network. An operation goes to every active target, so five hundred of
them would be in the way of the others: those of a network that is stopped are set aside, and come back when it is
started, and a group is switched on or off in one press in the Targets dialog. A target the person had already is left
as it is. Deleting the network takes its targets, its group, its profile and its map away, and nothing else.

Where devices are chosen among the targets (a map, the port map's gateways, the Monitor form), past forty of them their
groups are chosen whole and a search brings up the others.

## Its map

*Open its map* makes one of the network's devices, names its networks after their site and what they are for, and reads
it. Opened again, it is the same map, as it was arranged.

## What it costs

Measured on Linux: 500 devices on 8 sites are made, started and among the targets in about four seconds, take 200 MB,
and are read whole, neighbours and MAC tables, in two. The form says the memory before anything is made. Everything
that was done a device at a time is done once for all of them: the credentials are written once, the bench is planned
once, and the devices start side by side. A browser has one thread for the devices and the window, and is offered 100
at most.
