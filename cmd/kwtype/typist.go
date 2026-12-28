package main

import (
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/ggilmore/kwtype/internal/xkb"
)

// keyboard presses keys by Linux input event code or, if HasKeysyms, by keysym.
type keyboard interface {
	Press(code uint32) error
	Release(code uint32) error

	HasKeysyms() bool
	PressKeysym(keysym uint32) error
	ReleaseKeysym(keysym uint32) error

	// Sync waits until earlier key events have been processed.
	Sync() error
}

// layoutSwitcher controls the desktop's active keyboard layout.
type layoutSwitcher interface {
	Current() (uint32, error)
	Set(layout uint32) error
}

// typist types text by pressing the keys that produce it.
type typist struct {
	keyboard keyboard
	keymap   *xkb.Keymap
	layouts  layoutSwitcher
	warnings io.Writer

	hold  time.Duration // between pressing and releasing a key
	delay time.Duration // between characters

	layout uint32 // active layout
}

// Linux input event codes, from linux/input-event-codes.h.
const (
	keyU         = 22
	keyLeftCtrl  = 29
	keyLeftShift = 42
	keySpace     = 57
	keyCapsLock  = 58
	keyRightAlt  = 100
)

// errSkipped means that typeAll had to leave some characters out.
var errSkipped = errors.New("some characters could not be typed")

// errUntypeable means that the keymap has no way to enter a character.
var errUntypeable = errors.New("cannot be typed")

// typeAll types text, then restores the original layout. Set capsLock if Caps
// Lock is on, to turn it off meanwhile.
func (t *typist) typeAll(text string, capsLock bool) (err error) {
	original, err := t.layouts.Current()
	if err != nil {
		return fmt.Errorf("get keyboard layout: %w", err)
	}
	t.layout = original

	if capsLock {
		if err := t.tap(keyCapsLock); err != nil {
			return err
		}
		defer func() { err = errors.Join(err, t.tap(keyCapsLock)) }()
		time.Sleep(20 * time.Millisecond)
	}

	defer func() {
		if t.layout != original {
			err = errors.Join(err, t.setLayout(original))
		}
	}()

	var skipped error
	for i, char := range text {
		if i > 0 {
			time.Sleep(t.delay)
		}

		err := t.typeChar(char)
		if errors.Is(err, errUntypeable) {
			fmt.Fprintf(t.warnings, "Skipped %q (U+%04X): %v\n", char, char, err)
			skipped = errSkipped
			continue
		}
		if err != nil {
			return fmt.Errorf("type %q: %w", char, err)
		}
	}
	return skipped
}

func (t *typist) typeChar(char rune) error {
	key, ok := t.keymap.Find(char, t.layout)
	if !ok && t.keyboard.HasKeysyms() {
		return t.typeKeysym(char)
	}
	if !ok {
		return t.typeCodepoint(char)
	}

	var modifiers []uint32
	switch key.Level {
	case 0:
	case 1:
		modifiers = []uint32{keyLeftShift}
	case 2:
		modifiers = []uint32{keyRightAlt}
	case 3:
		modifiers = []uint32{keyLeftShift, keyRightAlt}
	default:
		return fmt.Errorf("%w: unsupported level %d of key %d", errUntypeable, key.Level+1, key.Code)
	}

	if err := t.switchLayout(key.Layout); err != nil {
		return err
	}
	return t.chord(key.Code, modifiers...)
}

func (t *typist) typeKeysym(char rune) error {
	keysym, ok := xkb.Keysym(char)
	if !ok {
		return fmt.Errorf("%w: no such keysym", errUntypeable)
	}

	// After a keysym, KWin leaves the focused window on the first layout but
	// still reports the active one. Make them agree beforehand.
	if err := t.switchLayout(0); err != nil {
		return err
	}
	if err := t.keyboard.PressKeysym(keysym); err != nil {
		return err
	}
	time.Sleep(t.hold)
	return t.keyboard.ReleaseKeysym(keysym)
}

// typeCodepoint enters char as Ctrl+Shift+U, its hexadecimal code, then Space,
// which GTK and input methods such as IBus understand. The digits go without
// Shift or a layout switch, even where the layout needs one to type a digit:
// GTK accepts the plain keys, and Shift would cancel the sequence.
func (t *typist) typeCodepoint(char rune) error {
	var digitCodes []uint32
	for _, digit := range strconv.FormatInt(int64(char), 16) {
		key, ok := t.keymap.Find(digit, t.layout)
		if !ok {
			return fmt.Errorf("%w: no layout can type %q", errUntypeable, digit)
		}
		digitCodes = append(digitCodes, key.Code)
	}

	if err := t.chord(keyU, keyLeftCtrl, keyLeftShift); err != nil {
		return err
	}

	for _, code := range digitCodes {
		if err := t.tap(code); err != nil {
			return err
		}
	}
	return t.tap(keySpace)
}

// chord taps a key while holding modifiers.
func (t *typist) chord(code uint32, modifiers ...uint32) error {
	for _, modifier := range modifiers {
		if err := t.keyboard.Press(modifier); err != nil {
			return err
		}
	}
	if err := t.tap(code); err != nil {
		return err
	}
	for _, modifier := range modifiers {
		if err := t.keyboard.Release(modifier); err != nil {
			return err
		}
	}
	return nil
}

func (t *typist) tap(code uint32) error {
	if err := t.keyboard.Press(code); err != nil {
		return err
	}
	time.Sleep(t.hold)
	return t.keyboard.Release(code)
}

// switchLayout activates layout and waits until the desktop confirms it.
func (t *typist) switchLayout(layout uint32) error {
	if t.layout == layout {
		return nil
	}

	if err := t.setLayout(layout); err != nil {
		return err
	}

	confirmed := false
	for range 50 {
		time.Sleep(5 * time.Millisecond)
		if current, err := t.layouts.Current(); err == nil && current == layout {
			confirmed = true
			break
		}
	}
	if !confirmed {
		fmt.Fprintf(t.warnings, "Warning: KWin did not confirm the switch to layout %d; the following characters may be wrong\n", layout)
	}
	time.Sleep(20 * time.Millisecond)
	return nil
}

func (t *typist) setLayout(layout uint32) error {
	// Key events and layout changes reach KWin over different connections.
	// Without this, the new layout could apply to keys already sent.
	if err := t.keyboard.Sync(); err != nil {
		return err
	}

	if err := t.layouts.Set(layout); err != nil {
		return fmt.Errorf("set keyboard layout: %w", err)
	}
	t.layout = layout
	return nil
}
