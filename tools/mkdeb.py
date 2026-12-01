"""Packs Caduceus Link Desktop for Linux: a .deb for Debian, Ubuntu and their relatives, and a
.tar.gz with the same programs for every other system. Needs only Python 3, on any system.

python tools/mkdeb.py VERSION ARCH DESKTOP_BINARY CLI_BINARY RELAY_FOLDER OUT_FOLDER
ARCH is amd64 or arm64. RELAY_FOLDER holds caduceus-linux-amd64, caduceus-linux-arm64 and caduceus-relay.service.
"""
import gzip, hashlib, io, os, sys, tarfile

version, arch, desktop_bin, cli_bin, relay_dir, out_dir = sys.argv[1:7]
ROOT = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..")
APP = "caduceus-link-desktop"
HOME_PAGE = "https://github.com/Artur86k/caduceus-link"


def read(*parts):
    with open(os.path.join(*parts), "rb") as f:
        return f.read()


ENTRY = f"""[Desktop Entry]
Type=Application
Name=Caduceus Link Desktop
Comment=Your phone's private line to Hermes on this PC
Exec=caduceus-desktop
Icon={APP}
Terminal=false
Categories=Network;
StartupWMClass={APP}
""".encode()

COPYRIGHT = f"""Format: https://www.debian.org/doc/packaging-manuals/copyright-format/1.0/
Upstream-Name: Caduceus Link
Source: {HOME_PAGE}

Files: *
Copyright: 2026 The Caduceus Link authors
License: Apache-2.0
 On Debian systems the full text of the Apache License, Version 2.0 is in
 /usr/share/common-licenses/Apache-2.0. It is also in the file LICENSE of
 the source.
""".encode()

README = f"""Caduceus Link Desktop {version} for Linux

The PC side of Caduceus Link: it lets your paired phones reach Hermes Agent on this computer.

Start it:   ./caduceus-desktop
It shows its window, puts an icon in the top bar and adds itself to the desktop's menu.
It needs a Chromium-type browser for its window (Chrome, Chromium, Edge or Brave); with another
browser the page opens as an ordinary tab.

caduceus-desktop   the program with the window
caduceus           the command line: an agent without a window, a relay, a test client
relay/             the relay for Linux servers (x86-64 and ARM64) and its service file.
                   Caduceus Link Desktop installs it on your server for you, or you copy it by hand.

Settings, this PC's key and the paired phones are kept in ~/.config/caduceus.
Full instructions, the source and the licence: {HOME_PAGE}
""".encode()

# What goes where on the system: path, content, mode.
files = [
    ("usr/bin/caduceus-desktop", read(desktop_bin), 0o755),
    ("usr/bin/caduceus", read(cli_bin), 0o755),
    (f"usr/share/applications/{APP}.desktop", ENTRY, 0o644),
    (f"usr/share/icons/hicolor/128x128/apps/{APP}.png", read(ROOT, "internal", "desktop", "window.png"), 0o644),
    ("usr/share/caduceus-link/relay/caduceus-linux-amd64", read(relay_dir, "caduceus-linux-amd64"), 0o755),
    ("usr/share/caduceus-link/relay/caduceus-linux-arm64", read(relay_dir, "caduceus-linux-arm64"), 0o755),
    ("usr/share/caduceus-link/relay/caduceus-relay.service", read(relay_dir, "caduceus-relay.service"), 0o644),
    (f"usr/share/doc/{APP}/copyright", COPYRIGHT, 0o644),
]


def tar_gz(members, prefix="./", owner="root"):
    """members: (path, content, mode). Folders are added on the way. Times are zero, so the same input gives the same file."""
    raw = io.BytesIO()
    with tarfile.open(fileobj=raw, mode="w", format=tarfile.GNU_FORMAT) as t:
        seen = set()

        def folder(d):
            if d and d not in seen:
                folder(os.path.dirname(d))
                seen.add(d)
                info = tarfile.TarInfo(prefix + d + "/")
                info.type, info.mode, info.uname, info.gname = tarfile.DIRTYPE, 0o755, owner, owner
                t.addfile(info)

        for path, content, mode in members:
            folder(os.path.dirname(path))
            info = tarfile.TarInfo(prefix + path)
            info.size, info.mode, info.uname, info.gname = len(content), mode, owner, owner
            t.addfile(info, io.BytesIO(content))
    out = io.BytesIO()
    with gzip.GzipFile(fileobj=out, mode="wb", mtime=0, compresslevel=9) as g:
        g.write(raw.getvalue())
    return out.getvalue()


def ar(members):
    """The outer wrapping of a .deb: the plain "ar" format."""
    out = io.BytesIO()
    out.write(b"!<arch>\n")
    for name, content in members:
        out.write(f"{name:<16}{0:<12}{0:<6}{0:<6}{'100644':<8}{len(content):<10}`\n".encode())
        out.write(content)
        if len(content) % 2:
            out.write(b"\n")
    return out.getvalue()


installed_kib = sum(len(c) for _, c, _ in files) // 1024 + 1
control = f"""Package: {APP}
Version: {version}
Architecture: {arch}
Maintainer: The Caduceus Link authors <{HOME_PAGE}/issues>
Installed-Size: {installed_kib}
Section: net
Priority: optional
Homepage: {HOME_PAGE}
Recommends: zenity, python3-gi, gnome-shell-extension-appindicator
Suggests: chromium | google-chrome-stable, ffmpeg
Description: Your phone's private line to Hermes Agent on this PC
 Caduceus Link Desktop lets the phones you have paired reach Hermes Agent on
 this computer, through a relay on a server of your own. Everything between
 phone and PC is sealed end to end; the relay cannot read it.
 .
 The package holds the program with the window (caduceus-desktop), the
 command line (caduceus) and the relay for Linux servers, which the program
 can install on your server for you.
""".encode()
md5sums = "".join(f"{hashlib.md5(c).hexdigest()}  {p}\n" for p, c, _ in files).encode()

os.makedirs(out_dir, exist_ok=True)
deb = os.path.join(out_dir, f"{APP}_{version}_{arch}.deb")
with open(deb, "wb") as f:
    f.write(ar([
        ("debian-binary", b"2.0\n"),
        ("control.tar.gz", tar_gz([("control", control, 0o644), ("md5sums", md5sums, 0o644)])),
        ("data.tar.gz", tar_gz(files)),
    ]))

top = APP
plain = [
    (f"{top}/caduceus-desktop", read(desktop_bin), 0o755),
    (f"{top}/caduceus", read(cli_bin), 0o755),
    (f"{top}/relay/caduceus-linux-amd64", read(relay_dir, "caduceus-linux-amd64"), 0o755),
    (f"{top}/relay/caduceus-linux-arm64", read(relay_dir, "caduceus-linux-arm64"), 0o755),
    (f"{top}/relay/caduceus-relay.service", read(relay_dir, "caduceus-relay.service"), 0o644),
    (f"{top}/README.txt", README, 0o644),
    (f"{top}/LICENSE", read(ROOT, "LICENSE"), 0o644),
    (f"{top}/NOTICE", read(ROOT, "NOTICE"), 0o644),
]
tgz = os.path.join(out_dir, f"caduceus-link-desktop-{version}-linux-{arch}.tar.gz")
with open(tgz, "wb") as f:
    f.write(tar_gz(plain, prefix=""))
print(os.path.basename(deb), os.path.getsize(deb), "|", os.path.basename(tgz), os.path.getsize(tgz))
