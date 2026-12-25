# The layers of the map

The map says which device is plugged into which. A network is more than that: sites joined by tunnels, VLANs that stop at
the wrong switch, a link at 100 Mbit/s where the others have ten times that, a server everybody asks the time. Each of
these is a **layer**: something else drawn over the same devices, with a look of its own, that a person switches on when
they want it.

The native window's alone, like the map that stays (`live-map.md`).

## The rules

- **Off until asked for**, map by map, and kept with the map. *Layers* in the toolbar opens the list: each one says what
  it draws and from which devices it comes.
- **Nothing is asked of a device for a layer that is off.** One that is on is read when it is switched on, on Refresh,
  then with the rounds of the map, once a minute at most.
- **A device that has none of a layer's tables is not asked for them again** with the rounds; Refresh asks everybody.
- **One line, one meaning.** The shape says which layer it is of, the colour how it is, and what nobody knows is said to
  be unknown and never guessed.
- **What a layer adds is no device and no cable.** It is not counted as one, and changes neither who depends on whom nor
  the way the map is laid out where a cable already joins the two.
- **What was last said is kept** with the map, so that it opens as it was left.
- Every layer can be read in a list as well, what needs looking at first, and in the SVG.

## VPN

Read by what the VPN view reads (`vpn.md`), in fewer columns: Cisco's IPsec tables and the FortiGate's.

- **A tube**, from one device to the other. Violet when it is up, orange when it is in part, broken red when it is down,
  grey when the device no longer lists it or gives no state.
- **The other end is a device of the map** when one has the address the tunnel is with. Behind a provider's router that
  address is nobody's: the end is then the device whose networks are this one's the other way round, when there is one
  and no other. Two sites with the same networks are left apart.
- **Otherwise it is drawn as what it is**: a gateway, by its address, which can be added to the targets; the people
  connected, as one, with how many they are; past 24 gateways, one for all of them. "Hide what is only heard of" hides
  these too.
- **Both ends are asked**, and a tunnel one says is up and the other is not is orange, with why.
- **A Cisco lists a tunnel while it is up, and no longer.** One that was there is remembered as no longer listed since
  then: down, or not needed. A person who left is forgotten.
- **Over a cable, a tunnel is no second way.** Between two parts that nothing else joins it is the way, unless it is down:
  what is lost with a device, and the weak points, follow it.
- **The path goes through it** (`routes.md`): by its interface where a route leads there, as on a FortiGate; by the
  networks it takes where the address would leave for the Internet, as with a Cisco's crypto map.
- **With Traffic on**, what it carries is worked out from its own counters, each way. A tunnel has no speed of its own, so
  there is no share.

### Trying it

*Simulator → Generate a network…* has "Some sites joined by a VPN": a tunnel between the head office's firewall and the
router of two sites in three, one of the two reached by nothing else. With the breakdowns, the first tunnel beside a cable
is down, which nobody would notice without the layer.

## Next

In this order, each on its own and each off until asked for:

1. **What a link is.** Its speed (ifHighSpeed) as its look, from 100 Mbit/s to 100 Gbit/s; copper or fibre and the module in
   the port (MAU-MIB ifMauType, ENTITY-MIB); links that are one aggregate drawn as one (IEEE8023-LAG-MIB, by
   dot3adAggPortAttachedAggID); half duplex (EtherLike-MIB) in orange, two ends that do not agree on the speed too. Many
   devices do not say copper or fibre: unknown is then what is written.
2. **VLANs.** Trunk or access at each end, one VLAN chosen and lit wherever it goes, and where it is cut: allowed on one
   end of a trunk and not on the other, or two native VLANs on one cable. Q-BRIDGE-MIB (dot1qVlanCurrentEgressPorts,
   dot1qPvid), Cisco's vlanTrunkPortTable and vmVlan.
3. **Spanning tree.** The root, and the links that are there and blocked: BRIDGE-MIB dot1dStpPortState and
   dot1dStpDesignatedRoot, by VLAN on a Cisco. A blocked link carries nothing, and is no hot spot.
4. **Routing.** OSPF neighbours and BGP sessions with their state (OSPF-MIB, BGP4-MIB), and the address two routers share
   with which of them has it (VRRP-MIB, CISCO-HSRP-MIB).
5. **Services.** Who asks whom for the time, for names, for the right to connect, who is told of the traps and who
   supervises: CISCO-NTP-MIB, RADIUS-AUTH-CLIENT-MIB, SNMP-TARGET-MIB, and the connections and the ports listened on of the servers
   that answer SNMP (TCP-MIB, UDP-MIB, HOST-RESOURCES-MIB). LDAP and Zabbix are in no MIB: they are known by their ports,
   and said to be known that way.
6. **Everything that is plugged in.** The machines without SNMP, on the port they are on: the switches' MAC tables, the
   routers' ARP caches, the maker of the card, names by reverse DNS, and when a person ticks it what answers a ping or a
   few TCP ports. By default a count on each switch, and the machines themselves on one switch at a time: a map of five
   thousand computers shows nothing.

## Progress

- [x] The panel, and the VPN layer
- [ ] What a link is
- [ ] VLANs
- [ ] Spanning tree
- [ ] Routing
- [ ] Services
- [ ] Everything that is plugged in
