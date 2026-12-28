package main

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/ggilmore/kwtype/internal/xkb"
)

// desktop records what a typist does, in order. It is both the keyboard and
// the layout switcher.
type desktop struct {
	hasKeysyms bool
	layout     uint32
	events     []string
	pressErr   error
}

func (d *desktop) Press(code uint32) error {
	d.events = append(d.events, fmt.Sprintf("+%d", code))
	return d.pressErr
}

func (d *desktop) Release(code uint32) error {
	d.events = append(d.events, fmt.Sprintf("-%d", code))
	return nil
}

func (d *desktop) HasKeysyms() bool {
	return d.hasKeysyms
}

func (d *desktop) PressKeysym(keysym uint32) error {
	d.events = append(d.events, fmt.Sprintf("+%#x", keysym))
	return d.pressErr
}

func (d *desktop) ReleaseKeysym(keysym uint32) error {
	d.events = append(d.events, fmt.Sprintf("-%#x", keysym))
	return nil
}

func (d *desktop) Sync() error {
	d.events = append(d.events, "sync")
	return nil
}

func (d *desktop) Current() (uint32, error) {
	return d.layout, nil
}

func (d *desktop) Set(layout uint32) error {
	d.layout = layout
	d.events = append(d.events, fmt.Sprintf("layout%d", layout))
	return nil
}

func newTypist(t *testing.T, symbols string, d *desktop) *typist {
	t.Helper()

	keymap, err := xkb.Parse([]byte(fmt.Sprintf(`xkb_keymap {
		xkb_keycodes { include "evdev+aliases(qwerty)" };
		xkb_types { include "complete" };
		xkb_compat { include "complete" };
		xkb_symbols { include "pc+%s+inet(evdev)" };
	};`, symbols)))
	if err != nil {
		t.Fatal(err)
	}

	return &typist{keyboard: d, keymap: keymap, layouts: d, warnings: io.Discard}
}

func TestTypeAll(t *testing.T) {
	tests := []struct {
		name     string
		symbols  string
		capsLock bool
		text     string
		want     string
	}{
		{name: "types nothing for empty text", symbols: "us"},
		{name: "taps unshifted keys", symbols: "us", text: "ab", want: "+30 -30 +48 -48"},
		{name: "holds Shift", symbols: "us", text: "A", want: "+42 +30 -30 -42"},
		{name: "holds AltGr", symbols: "de", text: "@", want: "+100 +16 -16 -100"},
		{name: "holds Shift and AltGr", symbols: "us(intl)", text: "Á", want: "+42 +100 +30 -30 -42 -100"},
		{
			name: "switches layout after syncing and restores it", symbols: "us+ru:2", text: "aфa",
			want: "+30 -30 sync layout1 +30 -30 sync layout0 +30 -30",
		},
		{
			name: "restores a layout left active by the last character", symbols: "us+ru:2", text: "ф",
			want: "sync layout1 +30 -30 sync layout0",
		},
		{
			name: "enters characters missing from the layout by codepoint", symbols: "us", text: "é",
			want: "+29 +42 +22 -22 -29 -42 +18 -18 +10 -10 +57 -57",
		},
		{
			name: "enters codepoints without switching layout", symbols: "ru+us:2", text: "é",
			want: "+29 +42 +22 -22 -29 -42 +18 -18 +10 -10 +57 -57",
		},
		{
			name: "enters codepoint digits without Shift", symbols: "fr", text: "–", // 2013
			want: "+29 +42 +22 -22 -29 -42 +3 -3 +11 -11 +2 -2 +4 -4 +57 -57",
		},
		{
			name: "turns Caps Lock off and back on", symbols: "us", capsLock: true, text: "a",
			want: "+58 -58 +30 -30 +58 -58",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			desktop := &desktop{}
			typist := newTypist(t, test.symbols, desktop)

			if err := typist.typeAll(test.text, test.capsLock); err != nil {
				t.Fatal(err)
			}

			if got := strings.Join(desktop.events, " "); got != test.want {
				t.Errorf("events:\n got %s\nwant %s", got, test.want)
			}
			if desktop.layout != 0 {
				t.Errorf("layout left at %d, want 0", desktop.layout)
			}
		})
	}

	t.Run("sends keysyms for characters missing from every layout", func(t *testing.T) {
		desktop := &desktop{hasKeysyms: true}
		typist := newTypist(t, "us", desktop)

		if err := typist.typeAll("a—🎉", false); err != nil {
			t.Fatal(err)
		}

		if want := []string{"+30", "-30", "+0xaa9", "-0xaa9", "+0x101f389", "-0x101f389"}; !slices.Equal(desktop.events, want) {
			t.Errorf("events = %v, want %v", desktop.events, want)
		}
	})

	t.Run("sends keysyms from the first layout", func(t *testing.T) {
		desktop := &desktop{hasKeysyms: true, layout: 1}
		typist := newTypist(t, "us+ru:2", desktop)

		if err := typist.typeAll("ф—ф", false); err != nil {
			t.Fatal(err)
		}

		want := "+30 -30 sync layout0 +0xaa9 -0xaa9 sync layout1 +30 -30"
		if got := strings.Join(desktop.events, " "); got != want {
			t.Errorf("events:\n got %s\nwant %s", got, want)
		}
	})

	t.Run("skips a character that no layout can enter and types the rest", func(t *testing.T) {
		desktop := &desktop{}
		typist := newTypist(t, "ru", desktop)

		err := typist.typeAll("фéф", false)
		if !errors.Is(err, errSkipped) {
			t.Fatalf("typeAll error = %v, want errSkipped", err)
		}

		if want := []string{"+30", "-30", "+30", "-30"}; !slices.Equal(desktop.events, want) {
			t.Errorf("events = %v, want %v", desktop.events, want)
		}
	})

	t.Run("stops at a keyboard error", func(t *testing.T) {
		pressErr := errors.New("press failed")
		desktop := &desktop{pressErr: pressErr}
		typist := newTypist(t, "us", desktop)

		err := typist.typeAll("ab", false)
		if !errors.Is(err, pressErr) {
			t.Fatalf("typeAll error = %v, want %v", err, pressErr)
		}

		if want := []string{"+30"}; !slices.Equal(desktop.events, want) {
			t.Errorf("events = %v, want %v", desktop.events, want)
		}
	})
}
