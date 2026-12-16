# To do

Local development builds. Items marked complete have been implemented. Network checks still needed are listed below.

## The relay on the PC, set up from Desktop

See [docs/RELAY.md](docs/RELAY.md) for Desktop setup, private networks and phone checks.

**In Desktop**

- [x] A fourth choice on the first screen, next to the three it has: **Run the relay on this PC (no server)**.
- [x] Run the relay inside Desktop, so there is no second program to start and no autostart to set up.
- [x] Ask for the public address, as a number or a name, and the port.
- [x] Make the invite and connect to it without anything to paste.
- [x] Connect to the relay on the PC by its local address, so a router without NAT loopback is no obstacle and no `hosts` line is needed.
- [x] A field on the **Relay** page to change the address later, for a connection whose address changes, and a way to tell the paired phones the new one.
- [x] A line in the Setup check for this arrangement.

**The check from outside**

- [x] Diagnose failed outside access with a mobile connection check, router WAN IPv4 and home Wi-Fi result. A phone timeout alone cannot distinguish the firewall, a missing forward and carrier-grade NAT.
- [x] There is no server of ours to connect back from. Let the paired phone do the test over mobile data.

**Left to the user, and said so in the window**

- [x] The port forward on the router. UPnP could do it on some routers, but many have it switched off: not in a first version.
- [x] The question Windows Firewall asks when the relay starts to listen.

**To make clear in the window and in the docs**

- [x] One port of the home router is open to the internet. Only the relay listens there, and it serves only enrolled devices.
- [x] The home address is in every pairing. A dynamic DNS name keeps phones connected when the address changes.
- [x] It does not work behind carrier-grade NAT.

**To test**

- [ ] Through a real router with a port forward, from a phone on mobile data.
- [ ] With a dynamic DNS name, across a change of address.
- [ ] Inside a private network or VPN, with nothing forwarded (docs/RELAY.md, variant E).

## Smaller things

- [x] Rename the command line for Windows to `caduceus-link-cli-VERSION-windows-x64.exe`, and put a "Which file to download" table into the notes of each release. Prepared in `tools/release.sh` and `tools/release-files.md`, in effect from the release after 0.1.17.
- [x] Provide Copy, Share and Find in chat on user messages and completed answers in Android.
