package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/godbus/dbus/v5"
)

// kwinLayouts switches layouts through KWin's D-Bus service.
type kwinLayouts struct {
	object dbus.BusObject
}

func newKWinLayouts(bus *dbus.Conn) kwinLayouts {
	return kwinLayouts{object: bus.Object("org.kde.keyboard", "/Layouts")}
}

func (l kwinLayouts) Current() (layout uint32, err error) {
	err = l.object.Call("org.kde.KeyboardLayouts.getLayout", 0).Store(&layout)
	return layout, err
}

func (l kwinLayouts) Set(layout uint32) error {
	return l.object.Call("org.kde.KeyboardLayouts.setLayout", 0, layout).Err
}

// capsLockOn reports whether a Caps Lock light is on. ledDir is normally
// /sys/class/leds. Wayland clients can't ask for this without keyboard focus.
func capsLockOn(ledDir string) bool {
	paths, _ := filepath.Glob(filepath.Join(ledDir, "*capslock*", "brightness"))
	for _, path := range paths {
		text, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		brightness, err := strconv.Atoi(strings.TrimSpace(string(text)))
		if err == nil {
			return brightness > 0
		}
	}
	return false
}
