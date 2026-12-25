# Routes, and the path an address takes

Asked for in #371: the routing tables of one or several devices, whole, in one table. The question behind it is most
often "where does this address go, and where does it get lost", so the map answers that one.

Both are the native window's, read when asked, over SNMP, and kept nowhere.

## The Routes view

*Network → Routes*: the devices chosen, read eight at a time, every route a row.

- **Three tables**, the newest first: `inetCidrRouteTable` (RFC 4292, IPv6 too), `ipCidrRouteTable` (RFC 2096),
  `ipRouteTable` (RFC 1213). An older one is read only while no IPv4 route was found: a device that has the newest often
  has the others as well, with the same routes, and some give IPv6 alone in it. RFC 1354's `ipForwardTable` is left out:
  a device that has it has `ipRouteTable`.
- **Columns**: device, destination, next hop with the device it is an address of, interface, origin, metric, age; the
  autonomous system and the status when some route has something to say there.
- **An address looked for** leaves the routes that take it: on each device, all those of the longest prefix that holds
  it. The table does not say which of several are used at once, so all are shown.
- **What is missing is said**, device by device: one that gives no routing table, one that stopped before its end, the
  rows that could not be read. 100 000 routes are read of a device at most.
- **CSV** of the rows shown, in the order shown.

## The path on the map

*Network → Topology → Path*: from a device to an address or another device, chosen on the map or written. The devices and
the links on the way stand out, and the panel says each one's route.

- **Followed, not computed.** The first device is asked which of its routes takes the address, then the device that has
  the next hop's address, and so on. Nothing is sent to the address itself.
- **A few requests a device**, however long its table: the tables are indexed by destination and an IPv4 address is in
  thirty-three prefixes, so a GETNEXT for each says which one has a route. Reading the table of a router with a hundred
  thousand routes would take minutes and load it.
- **A next hop several routers away**, as BGP's is, is itself looked up until one on the wire is found.
- **Several routes of one metric** are followed side by side. They may meet again; one that comes back to a device it went
  through is a loop.
- **Between two routers**, the switches are the map's: the shortest way over its links, or a dashed line where it has none.
- **It ends** at the device that has the address, on its network, at a next hop that is no device of the map (a provider's),
  or it is lost: no route, a route that refuses or drops, a loop. A device that does not answer, gives no routes or is only
  named by a neighbour ends what is known, and is not said to be the fault.
- **The way back** is another question, asked of the other end: the two need not be the same.

What it does not say: whether a firewall lets the packet through, what an address translation makes of it, or what a policy
decides beside the table.

## Through a tunnel

With the map's VPN layer on, a path goes through a tunnel to the device at its other end (`map-layers.md`): where a route
leaves by the tunnel's interface, and where an address the tunnel is for would otherwise leave for the Internet.

## Simulated networks

The routers of a generated network share their routes, as OSPF would have it, so a path crosses from one site to another
(`pkg/simulator/routing.go`). A branch's router has an address in the head office's network on the port it is cabled by.

## Later

- Routes by VRF: they are in MPLS-L3VPN-STD-MIB or behind an SNMPv3 context, and differ by vendor.
- Next hops that are IPv6 link-local addresses, which name no device by themselves.

## Progress

- [x] 1. The Routes view
- [x] 2. The path on the map
