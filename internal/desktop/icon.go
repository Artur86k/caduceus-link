package desktop

import _ "embed"

// Icon is the tray icon, a 32 by 32 PNG.
//
//go:embed icon.png
var Icon []byte

// WindowIcon is the same picture at 128 by 128, for the window's title bar, the taskbar and the page.
//
//go:embed window.png
var WindowIcon []byte
