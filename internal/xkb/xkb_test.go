package xkb

import (
	"fmt"
	"testing"
)

// parseSymbols compiles a keymap from the system's XKB data.
func parseSymbols(t *testing.T, symbols string) *Keymap {
	t.Helper()

	text := fmt.Sprintf(`xkb_keymap {
		xkb_keycodes { include "evdev+aliases(qwerty)" };
		xkb_types { include "complete" };
		xkb_compat { include "complete" };
		xkb_symbols { include "pc+%s+inet(evdev)" };
	};`, symbols)
	keymap, err := Parse([]byte(text + "\x00"))
	if err != nil {
		t.Fatal(err)
	}

	return keymap
}

func TestFind(t *testing.T) {
	const (
		key2     = 3
		keyQ     = 16
		keyY     = 21
		keyA     = 30
		keyZ     = 44
		keySlash = 53
	)
	tests := []struct {
		name      string
		symbols   string
		char      rune
		preferred uint32
		want      Key
	}{
		{"unshifted", "us", 'a', 0, Key{Code: keyA}},
		{"shifted", "us", '?', 0, Key{Code: keySlash, Level: 1}},
		{"follows the layout's key positions", "de", 'z', 0, Key{Code: keyY}},
		{"AltGr", "de", '@', 0, Key{Code: keyQ, Level: 2}},
		{"Shift+AltGr", "us(intl)", 'Á', 0, Key{Code: keyA, Level: 3}},
		{"shared character stays on the preferred layout", "us+de:2", 'y', 1, Key{Code: keyZ, Layout: 1}},
		{"falls back to an earlier layout", "us+ru:2", 'a', 1, Key{Code: keyA, Layout: 0}},
		{"falls back to a later layout", "us+ru:2", 'ф', 0, Key{Code: keyA, Layout: 1}},
		{"wraps a stale preferred layout", "us", '2', 5, Key{Code: key2}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			keymap := parseSymbols(t, test.symbols)

			got, ok := keymap.Find(test.char, test.preferred)
			if !ok {
				t.Fatalf("Find(%q) found nothing", test.char)
			}

			if got != test.want {
				t.Errorf("Find(%q) = %+v, want %+v", test.char, got, test.want)
			}
		})
	}

	t.Run("reports characters missing from every layout", func(t *testing.T) {
		keymap := parseSymbols(t, "us")

		for _, char := range []rune{'ф', '🎉', 0} {
			if key, ok := keymap.Find(char, 0); ok {
				t.Errorf("Find(%q) = %+v, want nothing", char, key)
			}
		}
	})
}

func TestParse(t *testing.T) {
	t.Run("rejects an invalid keymap", func(t *testing.T) {
		if _, err := Parse([]byte("not a keymap")); err == nil {
			t.Error("Parse succeeded")
		}
	})

	t.Run("rejects an empty keymap", func(t *testing.T) {
		if _, err := Parse(nil); err == nil {
			t.Error("Parse succeeded")
		}
	})
}
