# Where the relay can run

The relay is the meeting point of the phone and the PC. Both dial out to it, and it passes sealed bytes between them without being able to read them. It is one small program and needs one thing: an address that the phone can reach from wherever it is.

You can run the relay inside Desktop or on a separate server. This page covers both options and the network access each one needs.

```mermaid
flowchart TD
    Q1{"Do you have a server<br/>with a public address?"}
    Q1 -->|yes| A["A: the relay on the server"]
    Q1 -->|no| Q2{"Does your home connection have<br/>a public address of its own?"}
    Q2 -->|"yes, and it never changes"| B["B: the relay on the PC,<br/>one port forwarded"]
    Q2 -->|"yes, but it changes"| C["C: as B, with a<br/>dynamic DNS name"]
    Q2 -->|"no, the provider shares<br/>one address among many"| Q3{"Do your phone and PC share<br/>a private network or VPN?"}
    Q3 -->|yes| E["E: the relay on the PC,<br/>reached inside that network"]
    Q3 -->|no| A2["A: a server, which can be<br/>a free cloud machine"]
```

| Variant | You need | Open to the internet | Tried |
|---|---|---|---|
| **A.** A server | A Linux server with a public address | One port on the server | Yes, this is the usual setup |
| **B.** The PC, fixed public address | A fixed public address at home, a port forward on the router | One port on your home router | The relay and the PC side on one Windows PC: yes. Through a router: not yet |
| **C.** The PC, changing public address | As B, and a dynamic DNS name | One port on your home router | Not yet |
| **D.** Another device at home | As B or C, and a device that is always on | One port on your home router | Not yet |
| **E.** Inside a private network | A VPN or mesh network that the phone and the PC are both in | Nothing | Not yet |

In every variant the chats are encrypted from the phone to the PC, so the place of the relay does not change who can read them. It changes what is reachable from the internet, and what the phone has to know to find your PC.

---

## A. The relay on a server

The setup the rest of the documentation describes. Desktop installs the relay for you over SSH: [README, Set up](../README.md#1-the-relay-the-easy-way).

Any small Linux machine with a public address will do, and that includes the free machines some cloud companies offer. The relay uses a few megabytes of memory and one TCP port, 47900 unless you choose another.

**For it:** nothing at home is reachable from the internet. Your home address is in no pairing code. It works whatever your home provider does.

**Against it:** a server to rent, or to sign up for.

---

## B. The relay on the PC, with a fixed public address

If your provider gives your home connection a public address that does not change, the PC can be its own relay. No server is needed.

```mermaid
flowchart LR
    Phone["Phone, anywhere"] -->|"TCP 47900 to your<br/>public address"| Router["Home router:<br/>forwards 47900 to the PC"]
    subgraph PC["The PC"]
        Relay["Relay<br/>caduceus relay run"]
        Desktop["Caduceus Link Desktop"]
        Hermes["Hermes"]
        Desktop -->|"dials the relay"| Relay
        Desktop --> Hermes
    end
    Router --> Relay
```

### Using the relay built into Desktop

1. On first setup, choose **Run the relay on this PC (no server)**. Enter the public IP address or a DNS name, the TCP port (default 47900) and your PC name. Select **Start relay and connect**. Desktop creates the invite and connects locally. This works without router loopback or a change to the PC's `hosts` file.
2. For access from the internet, reserve the PC's LAN address on the router. Forward just that TCP port to the same port on this PC. Allow Desktop through Windows Firewall if prompted. Only the relay listens on the forwarded port. Devices need an active pairing code or an existing pairing to reach the PC. Desktop does not change the router or the firewall.
3. Use **Phones** to pair. If the router cannot loop back to its public address, use mobile data for pairing. The **Setup check** shows whether the local connection works. Keep Desktop running and the link active.
4. On the paired phone, turn off Wi-Fi and VPN, enable mobile data, then open **Settings → PCs → Relay address → Test connection**. A fresh connection checks both the relay key and the PC key. Check the network named in the result. A test on home Wi-Fi only confirms access from there.

For a DNS error, check the name and current IP. For a refusal, check the port and that Desktop is running. A timeout alone cannot distinguish a missing forward, a firewall rule or carrier-grade NAT. Check the forwarding target and firewall, then ask the provider whether you have a public IPv4 address. Ordinary IPv4 forwarding will not work behind carrier-grade NAT. Consider a private VPN or variant A.

In **Relay → Mobile data test failed?**, enter the router's WAN IPv4 address and the result of a home Wi-Fi test. To run that test, temporarily enter the PC's LAN address and port in the phone's **Relay address** field and tap **Test connection**. Leave the saved address unchanged. Desktop uses these details locally to flag likely carrier-grade NAT, an upstream router, an address mismatch or a possible LAN access problem.

Each pairing stores the address. For an address change on the same relay, open **Relay → Address for phones** in Desktop and save the new host. On each connected phone tap **Get from PC** in **Settings → PCs**. If the old address has stopped working, type the new `host:port` there. Tap **Verify and save**. A failed check leaves the saved pairing unchanged. Keep the same port.

### Running a separate relay by hand

The following instructions, including the loopback workaround and separate startup, apply only to the standalone command-line relay.

1. **Get the command-line program.** From the [Releases](../../../releases) page take `caduceus-link-cli-VERSION-windows-x64.exe`. Put it into a folder that stays and name it `caduceus.exe`. On Linux the program `caduceus` comes with the Desktop package.

2. **Start the relay.** Give it a folder of its own for its key:

   ```
   caduceus relay run --listen :47900 --state "%LocalAppData%\Caduceus Link\relay"
   ```

   Windows Firewall asks once whether the program may accept connections: allow it. Leave the window open, or see "Start it with the PC" below.

3. **Forward the port.** In the router, forward TCP port 47900 from the internet to the PC's address in your home network. Give the PC a fixed address there, so the forward keeps pointing at it.

4. **Make the invite code.** In a second terminal:

   ```
   caduceus relay invite --public YOUR.PUBLIC.ADDRESS:47900 --state "%LocalAppData%\Caduceus Link\relay"
   ```

   It prints a code that begins `cad-relay:`. Treat it like a password.

5. **Connect Desktop.** Start Caduceus Link Desktop, choose **I have an invite code** and paste the code. Then pair the phone as usual.

**Check.** Desktop shows **Connected to** with your public address. Then switch the phone to mobile data and open the app: it connects. If Desktop connects and the phone does not, the port forward or the firewall is the cause.

### When Desktop itself cannot connect

Desktop and the phones all use the address in the invite code. Desktop is behind the router and calls the router's own public address from inside. Many routers pass such a call back in ("NAT loopback" or "hairpin"), some do not. When yours does not, use a name in place of the number (variant C, or a domain of your own), and tell the PC alone that this name is the PC itself, with a line in its `hosts` file:

```
127.0.0.1   home.example.org
```

The phones resolve the name to your public address, the PC to itself.

### Start it with the PC

On Windows, put a file `relay.bat` with the line of step 2 into the Startup folder, which opens with `shell:startup` in the Run dialog. On Linux, the file `deploy/caduceus-relay.service` of this repository is a systemd unit for the relay.

**For it:** no server, no cost, one hop less.

**Against it:**

- One port of your home router is open to the internet. Only the relay listens there, and it serves only PCs and phones that were enrolled with a code. It is still something a server would have kept away from your home.
- Your home address is in every invite and pairing code.
- It does not work when your provider shares one public address among many customers (carrier-grade NAT), which is common with mobile internet. Compare the address your router shows as its own with the one a "what is my IP" page shows: when they differ, you have no public address.

---

## C. The same, with an address that changes

Most home connections have a public address that changes from time to time. The phones would lose the PC at each change. A dynamic DNS name solves it: a small service keeps a name pointing at your current address, and many routers can update it by themselves.

Follow variant B and enter the dynamic DNS name in Desktop. With the standalone command use `--public home.example.org:47900`. Keep the DNS record updated as your IP changes. Phones can keep the same name.

---

## D. Another device at home

Anything that is always on can carry the relay in place of the PC: a small single-board computer, a home server, a NAS that runs Linux programs. The files `caduceus-link-relay-VERSION-linux-amd64` and `-arm64` are the relay for such devices, installed as on a server: [README, the relay by hand](../README.md#1-the-relay-by-hand).

The router forwards the port to that device, and the rest is variant B or C. The gain is small, since the PC must be on for a chat anyway. It is worth it when several PCs share the relay.

---

## E. Inside a private network, with nothing open

When the phone and PC share a private network, choose **Run the relay on this PC (no server)** and use the PC's private IP or VPN name. Skip router forwarding. Restrict inbound access to the intended network in the firewall. Leave that network or VPN active when you run **Test connection**.

| Network | Where the phone reaches the PC |
|---|---|
| Your home Wi-Fi | At home only |
| A VPN into your home network, or a mesh network such as WireGuard or Tailscale | Wherever the VPN is up on the phone |

**For it:** nothing is reachable from the internet, and no server is needed.

**Against it:** the VPN must be running on the phone for the app to connect, and it is one more thing to set up and keep working.

---

## Changing the variant later

A PC is registered with one relay, and each phone is paired through it. To move:

1. Set up the new relay and make its invite code.
2. In Desktop, **Relay**, **Disconnect from this relay…**, then connect with the new code.
3. Pair each phone again. The chats stay, since they are kept by Hermes on the PC.
