# The layers of the map

The map says which device is plugged into which. A network is more than that: sites joined by tunnels, VLANs that stop at
the wrong switch, a link at 100 Mbit/s where the others have ten times that, a server everybody asks the time. Each of
these is a **layer**: something else drawn over the same devices, with a look of its own, that a person switches on when
they want it.

The native window's alone, like the map that stays (`live-map.md`).

## The rules

- **Off until asked for**, map by map, and kept with the map. *Layers* in the toolbar opens the panel: each one says what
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

## What a link is

Read by whatever says it, since no single MIB says it all and most devices answer one of them: MAU-MIB for what the port
is, ENTITY-MIB for the module in it, EtherLike-MIB for how it was negotiated, IF-MIB for its speed, and three tables for
the ports that work as one (IEEE8023-LAG-MIB, Cisco's PAgP, IF-MIB's own stack).

- **As wide as it is fast**, whatever is behind it, from 100 Mbit/s to 100 Gbit/s; the speed is written on the links
  between switches and routers.
- **Of the colour of what it is made of**: copper, fibre with a light core, grey when neither end says. One end's word
  stands for both; two ends that contradict each other have something between them, and that is said.
- **Those that work as one have a ring round them**, as on a network drawing, with how many they are.
- **Orange is what loses packets or capacity**: one end half duplex and the other full; a link at 100 Mbit/s between two
  gigabit ports, most often a broken pair; an aggregate that lost a port, or that the other end does not know of. An
  aggregate is judged by all of its ports, those with no neighbour included.
- The hardware tables are walked only on a device that says which part is which port: a chassis has thousands of parts.

On a simulated network with breakdowns, one cable is of each of the first two sorts, and an access switch has two cables
to the core that work as one.

## VLANs

A Cisco says it in its own tables, which trunk lets what through (CISCO-VTP-MIB) and which VLAN a port is in
(CISCO-VLAN-MEMBERSHIP-MIB); the others in Q-BRIDGE-MIB, what is so now before what they were told.

- **A link has the colour of its VLAN**, and a trunk a strand for each, five at most. A number is always beside the colour.
- **One pressed is lit wherever it goes**, its machines with it, the rest of the map standing back: in the list, on a
  link's details or a device's.
- **What goes through a link is what both of its ends let through.** A VLAN both switches have and one end stops is
  orange: what is in it on one side does not reach the other that way. One that a single switch has ends there, and
  nothing is wrong.
- **Two native VLANs on a trunk are orange** too: the two are one there. Between two ports that are each of one VLAN it is
  only said: a switch left on its VLAN 1 behind a port of another is how many are plugged in.
- A VLAN in several pieces says so. On separate sites it is as it should be; on one site something stops it, or a switch
  between the two does not have it.

With the cabling as well, the colours are the VLANs' and the widths the speeds': a link has one colour, that of what is the
matter with it, then its VLANs, then what it is made of.

## Spanning tree

BRIDGE-MIB gives the tree of VLAN 1 on a Cisco and the only one on the others; CISCO-STP-EXTENSIONS-MIB what each port is in
the tree of every VLAN.

- **The root is named on the map**, over the device, and the links that lead to it are lit.
- **A link that is closed is dashed**, with a bar at the end that closes it, whatever the other layers say of it: nothing goes
  through it, and it is there if another falls. One closed for some VLANs only keeps its look, and says for which.
- **What is said first** is a tree that changed within the hour, then a root nobody chose: with the priority every switch
  comes with, the lowest address wins, and that is often the oldest switch.
- Two ends that do not have the same root are said and not marked: it is how a routed link between two switches is.

## Routing

OSPF-MIB, BGP4-MIB and CISCO-EIGRP-MIB give each router's neighbours and how the session with each is; VRRP-MIB, VRRPV3-MIB
and CISCO-HSRP-MIB the addresses several of them share.

- **A session is an arc** beside the cable, in the colour of its protocol: who exchanges routes with whom is not who is
  plugged into whom. One that is not established is dashed, amber while it is being set up, red when it is down, grey when
  a person closed it.
- **A router that is not on the map is drawn** at the far end, named after its autonomous system: BGP is mostly spoken with a
  provider. It is no device of the map and is not counted as one.
- **What OSPF leaves between two routers of one network that both speak to the designated one** (2-Way) is no fault, and is
  not drawn: it is counted in the details.
- **A neighbour that OSPF or EIGRP lost disappears from their tables.** What was there is remembered for a week and drawn
  as down, or an outage would be a line less and nothing more.
- **For an address that is shared**, a badge says who answers for it and who would. What is said first is two that answer at
  once, then nobody that does, then one with nobody to take over.
- A session stuck in ExStart or in Init says what that usually is: two MTUs, or a filter on the way.

## Services

Who asks whom for the time, for names, for the right to connect, who is told of what happens and who supervises. Two ways of
knowing it, which are not worth the same:

- **What a device was configured with**: CISCO-NTP-MIB and NTPv4-MIB, CISCO-DNS-CLIENT-MIB, RADIUS-AUTH-CLIENT-MIB,
  CISCO-AAA-SERVER-MIB, CISCO-SYSLOG-MIB, SNMP-TARGET-MIB.
- **What is seen by its ports and its connections** (TCP-MIB, UDP-MIB): LDAP, Kerberos and Zabbix are in no MIB. It is said to
  be known that way, since a connection at the moment of the reading is all there is.

- **A server has a badge** with what it gives. **The lines are drawn for the one service or the one device chosen**, from each
  that asks to the server, wider where it arrives: drawn for all, there would be nothing else to see.
- **What is wrong** comes first: a clock nobody sets, a server that does not answer, and a server that lists the ports it
  listens on without the one it is asked on. A RADIUS server is only counted, so it is two readings that say it stopped: its
  timeouts grew and its answers did not.
- **Listening for the time says nothing**: whoever asks for it listens on the same port. Listening for the rest does, but not
  on a router or a switch, which listen for more than they are asked.
- **A server that is not on the map is drawn**, as a provider's router is, and so is this computer when devices send it their
  notifications.
- At most four thousand rows of a table of connections are read: a busy server has more, and who is at their end is known
  long before.

## Everything that is plugged in

The computers, the printers and the cameras that answer no SNMP. Three readings put together: the addresses each switch has
learnt on its ports, the IP addresses the routers' ARP caches have for them, and the names the DNS gives those. The maker of
the card is in the first half of its address (`pkg/oui`, the IEEE's list), unless the address is one a telephone or a virtual
machine made up, which is said.

- **A machine is on one port of one switch**: the one where nothing the map knows of is behind that port. Every switch of a
  VLAN has learnt every address, so what is learnt on a port that leads to another switch is that one's to say, and is not
  kept.
- **A map of five thousand computers shows nothing**, so a switch has their count over it, and they are drawn around the one
  that is chosen, as points on an arc over it. The pointer on one says which it is; the details list them, with the port, the
  VLAN, the addresses and the maker. The map's search finds one by whatever is known of it, on its switch.
- **What a device passes on is behind it**: the computer on a telephone's second port, what an access point has on the air,
  the virtual machines of a server.
- **A port with a crowd and nothing that says what is at its end** comes first in the panel: a small switch somebody plugged
  in, an access point nobody reads, a server with many in it. Which of the three it is cannot be told from there, so all three
  are said.
- **Nothing is sent to these machines on its own.** "See which answer" sends those of one switch a ping and tries eight usual
  ports; what they answer is not kept.
- An aggregate is one port, known by the switch at the end of any of its cables: read cable by cable, LLDP names the neighbour
  on the members and the addresses are learnt on the aggregate, and everything behind the core looked plugged into it.

## What the cables are, by whoever laid them

Asked for in #438. A port says copper or fibre, and a module what it is made for; none says which cable is in it, nor what
its label says. So a person writes the type (OS2, OM4, Cat 6A, DAC, or a word of theirs) and their own ID.

- **It is said of a port**, by the address the target is asked at and the port's name brought to one spelling, and read from
  either end. A cable is no thing of a map: described once, it is so on every map, and stays when the network is read again. A
  link with a known port at neither end has nothing to be known by, and is given nothing.
- **It is a document of its own** (`snmplens_native_cables`), a field a cable, as the plans are and for the same reason: an earlier
  version writes the maps' again from what it knows of it.
- **What contradicts it is said, and nothing is refused**: a type of another medium than the ports', a fibre the module at an end
  is not made for, an ID another cable of the map has. It is said in the link's panel and in the list, and is no fault of the
  network's: it is counted nowhere and alerts nobody.
- **On the map it is written with the Cabling layer**, on the line, the type and the ID, then the ID alone where there is no room
  for both, then nothing: never over a device. The links of an aggregate have one text.
- **Three hundred IDs are not typed one by one.** A list is read, a cable a line, and what becomes of each line is shown before
  anything is written. The links' CSV is such a list, so that it can be exported, filled in and read back. An empty cell takes
  nothing away.
- **On a plan it is a field of the cable**, whose type says the medium. When targets are created, what was written goes to their
  ports, unless something is said there already.
- In a team an operator writes and a reader reads, each what is on the ports of the devices they see. In Anonymous Mode an ID is
  masked on the screen and in what is exported, and finds nothing.

Left out: the length, the colour of the jacket, the date it was laid, and patch panels.

## Next

Nothing that was planned. What the layers know gathers the devices as well, other than by their network: `map-groups.md`.

## Progress

- [x] The panel, and the VPN layer
- [x] What a link is
- [x] VLANs
- [x] Spanning tree
- [x] Routing
- [x] Services
- [x] Everything that is plugged in
- [x] What the cables are
