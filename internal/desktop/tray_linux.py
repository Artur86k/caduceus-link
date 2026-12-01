#!/usr/bin/env python3
"""The icon of Caduceus Link Desktop in the top bar of a Linux desktop.

Started by the program itself with: tray_linux.py TITLE ICON_NAME ICON_FOLDER
It says what the person chose on its standard output, one word a line: "open" or "quit". Before
that it says "shown" when a desktop took the icon, or "nohost" when this desktop shows no such
icons. It ends when its standard input is closed, that is when the program ends.

It speaks the StatusNotifierItem protocol over D-Bus with the menu protocol "dbusmenu", which
GNOME (with the AppIndicator extension that Ubuntu ships), KDE, Cinnamon, XFCE and others show.
Only what a normal desktop installation has is used: Python 3 and its GLib bindings.
"""
import os
import sys

import gi

gi.require_version("Gio", "2.0")
from gi.repository import Gio, GLib  # noqa: E402

TITLE, ICON_NAME, ICON_DIR = sys.argv[1], sys.argv[2], sys.argv[3]
V = GLib.Variant

ITEM_XML = """<node><interface name="org.kde.StatusNotifierItem">
 <property name="Category" type="s" access="read"/>
 <property name="Id" type="s" access="read"/>
 <property name="Title" type="s" access="read"/>
 <property name="Status" type="s" access="read"/>
 <property name="WindowId" type="u" access="read"/>
 <property name="IconName" type="s" access="read"/>
 <property name="IconThemePath" type="s" access="read"/>
 <property name="ToolTip" type="(sa(iiay)ss)" access="read"/>
 <property name="ItemIsMenu" type="b" access="read"/>
 <property name="Menu" type="o" access="read"/>
 <method name="Activate"><arg type="i" direction="in"/><arg type="i" direction="in"/></method>
 <method name="SecondaryActivate"><arg type="i" direction="in"/><arg type="i" direction="in"/></method>
 <method name="ContextMenu"><arg type="i" direction="in"/><arg type="i" direction="in"/></method>
 <method name="Scroll"><arg type="i" direction="in"/><arg type="s" direction="in"/></method>
 <signal name="NewIcon"/>
 <signal name="NewTitle"/>
 <signal name="NewStatus"><arg type="s"/></signal>
</interface></node>"""

MENU_XML = """<node><interface name="com.canonical.dbusmenu">
 <property name="Version" type="u" access="read"/>
 <property name="TextDirection" type="s" access="read"/>
 <property name="Status" type="s" access="read"/>
 <property name="IconThemePath" type="as" access="read"/>
 <method name="GetLayout">
  <arg type="i" name="parentId" direction="in"/><arg type="i" name="recursionDepth" direction="in"/>
  <arg type="as" name="propertyNames" direction="in"/>
  <arg type="u" name="revision" direction="out"/><arg type="(ia{sv}av)" name="layout" direction="out"/>
 </method>
 <method name="GetGroupProperties">
  <arg type="ai" name="ids" direction="in"/><arg type="as" name="propertyNames" direction="in"/>
  <arg type="a(ia{sv})" name="properties" direction="out"/>
 </method>
 <method name="GetProperty">
  <arg type="i" name="id" direction="in"/><arg type="s" name="name" direction="in"/><arg type="v" name="value" direction="out"/>
 </method>
 <method name="Event">
  <arg type="i" name="id" direction="in"/><arg type="s" name="eventId" direction="in"/>
  <arg type="v" name="data" direction="in"/><arg type="u" name="timestamp" direction="in"/>
 </method>
 <method name="EventGroup">
  <arg type="a(isvu)" name="events" direction="in"/><arg type="ai" name="idErrors" direction="out"/>
 </method>
 <method name="AboutToShow"><arg type="i" name="id" direction="in"/><arg type="b" name="needUpdate" direction="out"/></method>
 <method name="AboutToShowGroup">
  <arg type="ai" name="ids" direction="in"/><arg type="ai" name="updatesNeeded" direction="out"/><arg type="ai" name="idErrors" direction="out"/>
 </method>
 <signal name="ItemsPropertiesUpdated"><arg type="a(ia{sv})"/><arg type="a(ias)"/></signal>
 <signal name="LayoutUpdated"><arg type="u"/><arg type="i"/></signal>
 <signal name="ItemActivationRequested"><arg type="i"/><arg type="u"/></signal>
</interface></node>"""

# The menu: what it says and the word sent to the program.
ITEMS = {1: ("Open " + TITLE, "open"), 2: ("Quit " + TITLE, "quit")}


def say(word):
    sys.stdout.write(word + "\n")
    sys.stdout.flush()


def item_props(i):
    return {"label": V("s", ITEMS[i][0]), "enabled": V("b", True), "visible": V("b", True)}


def layout():
    children = [V("(ia{sv}av)", (i, item_props(i), [])) for i in sorted(ITEMS)]
    return (0, {"children-display": V("s", "submenu")}, children)


def clicked(i, event):
    if event == "clicked" and i in ITEMS:
        say(ITEMS[i][1])


def menu_call(conn, sender, path, iface, method, params, invocation):
    a = params.unpack()
    if method == "GetLayout":
        invocation.return_value(V("(u(ia{sv}av))", (1, layout())))
    elif method == "GetGroupProperties":
        ids = [i for i in (a[0] or sorted(ITEMS)) if i in ITEMS]
        invocation.return_value(V("(a(ia{sv}))", ([(i, item_props(i)) for i in ids],)))
    elif method == "GetProperty":
        value = item_props(a[0]).get(a[1]) if a[0] in ITEMS else None
        invocation.return_value(V("(v)", (value or V("s", ""),)))
    elif method == "Event":
        clicked(a[0], a[1])
        invocation.return_value(None)
    elif method == "EventGroup":
        for event in a[0]:
            clicked(event[0], event[1])
        invocation.return_value(V("(ai)", ([],)))
    elif method == "AboutToShow":
        invocation.return_value(V("(b)", (False,)))
    elif method == "AboutToShowGroup":
        invocation.return_value(V("(aiai)", ([], [])))
    else:
        invocation.return_value(None)


def menu_prop(conn, sender, path, iface, name):
    return {"Version": V("u", 3), "TextDirection": V("s", "ltr"), "Status": V("s", "normal"), "IconThemePath": V("as", [])}.get(name)


def item_call(conn, sender, path, iface, method, params, invocation):
    if method in ("Activate", "SecondaryActivate"):
        say("open")
    invocation.return_value(None)


def item_prop(conn, sender, path, iface, name):
    return {
        "Category": V("s", "ApplicationStatus"),
        "Id": V("s", ICON_NAME),
        "Title": V("s", TITLE),
        "Status": V("s", "Active"),
        "WindowId": V("u", 0),
        "IconName": V("s", ICON_NAME),
        "IconThemePath": V("s", ICON_DIR),
        "ToolTip": V("(sa(iiay)ss)", (ICON_NAME, [], TITLE, "")),
        "ItemIsMenu": V("b", False),
        "Menu": V("o", "/MenuBar"),
    }.get(name)


def main():
    loop = GLib.MainLoop()
    bus = Gio.bus_get_sync(Gio.BusType.SESSION, None)
    name = "org.kde.StatusNotifierItem-%d-1" % os.getpid()
    bus.register_object("/StatusNotifierItem", Gio.DBusNodeInfo.new_for_xml(ITEM_XML).interfaces[0], item_call, item_prop, None)
    bus.register_object("/MenuBar", Gio.DBusNodeInfo.new_for_xml(MENU_XML).interfaces[0], menu_call, menu_prop, None)
    Gio.bus_own_name_on_connection(bus, name, Gio.BusNameOwnerFlags.NONE, None, None)

    def register(*_):
        try:
            bus.call_sync("org.kde.StatusNotifierWatcher", "/StatusNotifierWatcher", "org.kde.StatusNotifierWatcher",
                          "RegisterStatusNotifierItem", V("(s)", (name,)), None, Gio.DBusCallFlags.NONE, 3000, None)
            say("shown")
        except GLib.Error:
            say("nohost")

    # The desktop's part may start after this one, or be started again: register whenever it appears.
    Gio.bus_watch_name_on_connection(bus, "org.kde.StatusNotifierWatcher", Gio.BusNameWatcherFlags.NONE, register, lambda *_: say("nohost"))

    def parent_gone(source, condition):
        if condition & (GLib.IO_HUP | GLib.IO_ERR) or not sys.stdin.buffer.read1(4096):
            loop.quit()
            return False
        return True

    GLib.io_add_watch(sys.stdin.fileno(), GLib.IO_IN | GLib.IO_HUP | GLib.IO_ERR, parent_gone)
    loop.run()


if __name__ == "__main__":
    main()
