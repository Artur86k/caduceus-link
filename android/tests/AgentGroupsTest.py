"""Device check for the English Earlier chats screen. No chat contents are printed or sent.

Open Earlier chats, choose All and clear the search with the groups collapsed.
Pass the PC's visible agent names as arguments, e.g.
    python android/tests/AgentGroupsTest.py "Local" "Clean" "Reminder"
Use ANDROID_SERIAL when several phones are attached.
"""
import re
import subprocess
import sys
import time
import uuid
import xml.etree.ElementTree as ET


def shell(*args):
    return subprocess.check_output(["adb", "shell", *args], timeout=20)


def screen():
    dump = "/data/local/tmp/caduceus-" + uuid.uuid4().hex + ".xml"
    try:
        shell("uiautomator", "dump", dump)
        tree = ET.fromstring(shell("cat", dump))
    finally:
        shell("rm", "-f", dump)
    nodes = [node.attrib for node in tree.iter("node") if node.get("package") == "app.caduceus"]
    assert any(node["text"] == "Earlier chats" for node in nodes), "Open Earlier chats"
    assert any(node["text"] == "Search the chats" for node in nodes), "Clear the search"
    return nodes


def tap(node):
    x0, y0, x1, y1 = map(int, re.findall(r"\d+", node["bounds"]))
    shell("input", "tap", str((x0 + x1) // 2), str((y0 + y1) // 2))
    time.sleep(0.5)
    return screen()


def buttons(nodes):
    prefix = "New chat with "
    return [n["content-desc"][len(prefix):] for n in nodes if n["content-desc"].startswith(prefix)]


def run(names):
    assert len(names) >= 2, "Supply the visible agent names"
    nodes = screen()
    original = buttons(nodes)
    assert all(name in original for name in names), "Some agent groups are missing"
    assert "Model only" in original
    assert not any(n["content-desc"] == "Collapse" for n in nodes), "Collapse all groups first"
    nodes = tap(next(n for n in nodes if n["content-desc"] == "Expand"))
    nodes = tap(next(n for n in nodes if n["content-desc"] == "Collapse"))
    assert buttons(nodes) == original
    for name in names:
        chip = next((n for n in nodes if n["text"] == name), None)
        assert chip is not None, "Place the requested filters in view"
        nodes = tap(chip)
        assert buttons(nodes) == [name], "Filter did not isolate the requested agent"
        assert not any(n["text"] == "Agent unavailable" for n in nodes)
        nodes = tap(next(n for n in nodes if n["text"] == "All"))
        assert buttons(nodes) == original
    print("Agent groups, expand/collapse, filters and return to All passed.")


if __name__ == "__main__":
    run(sys.argv[1:])
