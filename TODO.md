# To do

Planned work that is not started. Nothing here is promised for a given release.

## The relay on the PC, set up from Desktop

For people whose home connection has a public address: no server to rent. It works today by hand, as [docs/RELAY.md](docs/RELAY.md) variant B describes. The aim is to make it one choice in Desktop.

**In Desktop**

- [ ] A fourth choice on the first screen, next to the three it has: **Run the relay on this PC (no server)**.
- [ ] Run the relay inside Desktop, so there is no second program to start and no autostart to set up.
- [ ] Ask for the public address, as a number or a name, and the port.
- [ ] Make the invite and connect to it without anything to paste.
- [ ] Connect to the relay on the PC by its local address, so a router without NAT loopback is no obstacle and no `hosts` line is needed.
- [ ] A field on the **Relay** page to change the address later, for a connection whose address changes, and a way to tell the paired phones the new one.
- [ ] A line in the Setup check for this arrangement.

**The check from outside**

- [ ] Test whether the port is reachable from the internet, and say what is wrong: no port forward, the firewall, or a provider that shares one address among many customers (carrier-grade NAT).
- [ ] There is no server of ours to connect back from. Let the paired phone do the test over mobile data.

**Left to the user, and said so in the window**

- [ ] The port forward on the router. UPnP could do it on some routers, but many have it switched off: not in a first version.
- [ ] The question Windows Firewall asks when the relay starts to listen.

**To make clear in the window and in the docs**

- [ ] One port of the home router is open to the internet. Only the relay listens there, and it serves only enrolled devices.
- [ ] The home address is in every pairing. A dynamic DNS name keeps phones connected when the address changes.
- [ ] It does not work behind carrier-grade NAT.

**To test**

- [ ] Through a real router with a port forward, from a phone on mobile data.
- [ ] With a dynamic DNS name, across a change of address.
- [ ] Inside a private network or VPN, with nothing forwarded (docs/RELAY.md, variant E).

## Smaller things

- [ ] Rename the command line for Windows to `caduceus-link-cli-VERSION-windows-x64.exe`, and put a "Which file to download" table into the notes of each release. Prepared in `tools/release.sh` and `tools/release-files.md`, in effect from the release after 0.1.17.
