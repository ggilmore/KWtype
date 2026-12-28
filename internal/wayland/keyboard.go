// Package wayland types on a virtual keyboard through KWin's Fake Input
// protocol. It implements only the parts of Wayland that this needs.
package wayland

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

// Object IDs, opcodes and enum values from the wayland and fake-input protocol
// definitions.
const (
	displayID          = 1
	displaySync        = 0
	displayGetRegistry = 1
	displayError       = 0

	registryBind   = 0
	registryGlobal = 0

	callbackDone = 0

	seatGetKeyboard        = 1
	seatCapabilities       = 0
	seatCapabilityKeyboard = 2

	keyboardKeymap   = 0
	keymapFormatText = 1

	fakeInputAuthenticate = 0
	fakeInputKeyboardKey  = 10
	fakeInputKeyVersion   = 4 // first version with keyboard_key
	keyReleased           = 0
	keyPressed            = 1
)

// ErrNoFakeInput means that the compositor does not offer Fake Input to this
// program: it is not KWin, or KWin has not granted access.
var ErrNoFakeInput = errors.New("compositor does not offer the Fake Input protocol")

// Keyboard is a virtual keyboard. Close it when done.
type Keyboard struct {
	conn *conn

	registry, seat, seatKeyboard, fakeInput uint32

	keymap []byte
}

// OpenKeyboard connects to the compositor named by WAYLAND_DISPLAY and waits up
// to timeout for a virtual keyboard to be ready.
//
//	keyboard, err := wayland.OpenKeyboard(time.Second)
//	if err != nil {
//		return err
//	}
//	defer keyboard.Close()
func OpenKeyboard(timeout time.Duration) (*Keyboard, error) {
	conn, err := dial()
	if err != nil {
		return nil, fmt.Errorf("connect to Wayland: %w", err)
	}

	keyboard := &Keyboard{conn: conn}
	if err := keyboard.setup(timeout); err != nil {
		conn.close()
		return nil, fmt.Errorf("set up virtual keyboard: %w", err)
	}

	return keyboard, nil
}

func (k *Keyboard) setup(timeout time.Duration) error {
	k.registry = k.conn.newID()
	if err := k.conn.send(displayID, displayGetRegistry, k.registry); err != nil {
		return err
	}
	if err := k.sync(timeout); err != nil {
		return err
	}
	if k.fakeInput == 0 {
		return ErrNoFakeInput
	}

	if err := k.conn.socket.SetReadDeadline(time.Now().Add(timeout)); err != nil {
		return err
	}
	for k.keymap == nil {
		if err := k.handleNext(); err != nil {
			return fmt.Errorf("wait for keymap: %w", err)
		}
	}
	return nil
}

// Keymap returns the compositor's keymap in XKB text format.
func (k *Keyboard) Keymap() []byte {
	return k.keymap
}

// Press holds down the key with a Linux input event code, such as KEY_A.
func (k *Keyboard) Press(code uint32) error {
	return k.conn.send(k.fakeInput, fakeInputKeyboardKey, code, uint32(keyPressed))
}

// Release lets go of a key held by Press.
func (k *Keyboard) Release(code uint32) error {
	return k.conn.send(k.fakeInput, fakeInputKeyboardKey, code, uint32(keyReleased))
}

// Sync waits until the compositor has processed every earlier Press and
// Release, and reports any protocol error they caused.
func (k *Keyboard) Sync() error {
	return k.sync(5 * time.Second)
}

func (k *Keyboard) sync(timeout time.Duration) error {
	callback := k.conn.newID()
	if err := k.conn.send(displayID, displaySync, callback); err != nil {
		return err
	}

	if err := k.conn.socket.SetReadDeadline(time.Now().Add(timeout)); err != nil {
		return err
	}
	for {
		ev, err := k.conn.next()
		if err != nil {
			return err
		}
		if ev.object == callback && ev.opcode == callbackDone {
			return nil
		}
		if err := k.handle(ev); err != nil {
			return err
		}
	}
}

// Close disconnects from the compositor. Call Sync first to be sure that every
// key was processed.
func (k *Keyboard) Close() error {
	return k.conn.close()
}

func (k *Keyboard) handleNext() error {
	ev, err := k.conn.next()
	if err != nil {
		return err
	}

	return k.handle(ev)
}

func (k *Keyboard) handle(ev event) error {
	switch {
	case ev.object == displayID && ev.opcode == displayError:
		return protocolError(ev)
	case ev.object == k.registry && ev.opcode == registryGlobal:
		return k.handleGlobal(ev)
	case ev.object == k.seat && ev.opcode == seatCapabilities:
		return k.handleCapabilities(ev)
	case ev.object == k.seatKeyboard && ev.opcode == keyboardKeymap:
		return k.handleKeymap(ev)
	}
	return nil
}

func protocolError(ev event) error {
	object, err := ev.uint32()
	if err != nil {
		return err
	}
	code, err := ev.uint32()
	if err != nil {
		return err
	}
	message, err := ev.string()
	if err != nil {
		return err
	}

	return fmt.Errorf("protocol error %d on object %d: %s", code, object, message)
}

func (k *Keyboard) handleGlobal(ev event) error {
	name, err := ev.uint32()
	if err != nil {
		return err
	}
	iface, err := ev.string()
	if err != nil {
		return err
	}
	version, err := ev.uint32()
	if err != nil {
		return err
	}

	switch {
	case iface == "wl_seat" && k.seat == 0:
		k.seat = k.conn.newID()
		return k.conn.send(k.registry, registryBind, name, iface, uint32(1), k.seat)

	case iface == "org_kde_kwin_fake_input" && k.fakeInput == 0 && version >= fakeInputKeyVersion:
		k.fakeInput = k.conn.newID()
		if err := k.conn.send(k.registry, registryBind, name, iface, uint32(fakeInputKeyVersion), k.fakeInput); err != nil {
			return err
		}
		return k.conn.send(k.fakeInput, fakeInputAuthenticate, "KWtype", "KDE Virtual Keyboard Input")
	}
	return nil
}

func (k *Keyboard) handleCapabilities(ev event) error {
	capabilities, err := ev.uint32()
	if err != nil {
		return err
	}
	if capabilities&seatCapabilityKeyboard == 0 || k.seatKeyboard != 0 {
		return nil
	}

	k.seatKeyboard = k.conn.newID()
	return k.conn.send(k.seat, seatGetKeyboard, k.seatKeyboard)
}

func (k *Keyboard) handleKeymap(ev event) error {
	fd, err := k.conn.takeFD()
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(fd), "keymap")
	defer file.Close()

	format, err := ev.uint32()
	if err != nil {
		return err
	}
	size, err := ev.uint32()
	if err != nil {
		return err
	}
	if format != keymapFormatText {
		return fmt.Errorf("unsupported keymap format %d", format)
	}
	if size == 0 {
		return errors.New("empty keymap")
	}

	// The descriptor's read offset is shared with the compositor, so map the
	// file instead of reading it.
	mapped, err := syscall.Mmap(fd, 0, int(size), syscall.PROT_READ, syscall.MAP_PRIVATE)
	if err != nil {
		return fmt.Errorf("map keymap: %w", err)
	}
	defer syscall.Munmap(mapped)

	k.keymap = append([]byte(nil), mapped...)
	return nil
}
