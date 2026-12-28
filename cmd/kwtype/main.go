// Kwtype types text into the focused window on KDE Plasma Wayland.
package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/spf13/pflag"

	"github.com/ggilmore/kwtype/internal/wayland"
	"github.com/ggilmore/kwtype/internal/xkb"
)

const version = "0.1.0"

func main() {
	flags := pflag.NewFlagSet("kwtype", pflag.ContinueOnError)
	flags.SortFlags = false
	flags.Usage = func() {
		fmt.Printf("Usage: kwtype [options] text\nVirtual keyboard input tool for KDE Wayland\n\nOptions:\n%s", flags.FlagUsages())
	}
	delay := flags.Uint32P("key-delay", "d", 0, "Delay `N` milliseconds between keys")
	hold := flags.Uint32P("key-hold", "H", 2, "Hold each key for `N` milliseconds")
	flags.Bool("no-flush", false, "Accepted for compatibility; has no effect")
	showVersion := flags.BoolP("version", "v", false, "Show the version")

	err := flags.Parse(os.Args[1:])
	if errors.Is(err, pflag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if *showVersion {
		fmt.Println("KWtype " + version)
		return
	}

	err = run(strings.Join(flags.Args(), ""), time.Duration(*hold)*time.Millisecond, time.Duration(*delay)*time.Millisecond)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		if errors.Is(err, wayland.ErrNoFakeInput) {
			fmt.Fprintln(os.Stderr, "KWin only allows programs whose installed desktop file requests it. Run install.sh, and use the installed kwtype.")
		}
		if errors.Is(err, errSkipped) {
			os.Exit(2)
		}
		os.Exit(1)
	}
}

func run(text string, hold, delay time.Duration) error {
	keyboard, err := wayland.OpenKeyboard(time.Second)
	if err != nil {
		return err
	}
	defer keyboard.Close()

	keymap, err := xkb.Parse(keyboard.Keymap())
	if err != nil {
		return err
	}

	bus, err := dbus.ConnectSessionBus()
	if err != nil {
		return fmt.Errorf("connect to D-Bus: %w", err)
	}
	defer bus.Close()

	typist := typist{
		keyboard: keyboard,
		keymap:   keymap,
		layouts:  newKWinLayouts(bus),
		warnings: os.Stderr,
		hold:     hold,
		delay:    delay,
	}
	err = typist.typeAll(text, capsLockOn("/sys/class/leds"))

	// Exiting before KWin has read the last keys could drop them.
	return errors.Join(err, keyboard.Sync())
}
