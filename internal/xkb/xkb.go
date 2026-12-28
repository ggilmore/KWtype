// Package xkb finds which key types a character in an XKB keymap.
package xkb

/*
#cgo pkg-config: xkbcommon
#include <stdlib.h>
#include <xkbcommon/xkbcommon.h>
*/
import "C"

import (
	"bytes"
	"errors"
	"runtime"
	"unsafe"
)

// Keymap is a compiled XKB keymap, holding one or more layouts.
type Keymap struct {
	ptr *C.struct_xkb_keymap
}

// Parse compiles a keymap in XKB text format, as sent by a Wayland compositor.
// A trailing NUL is allowed.
func Parse(text []byte) (*Keymap, error) {
	ctx := C.xkb_context_new(C.XKB_CONTEXT_NO_FLAGS)
	if ctx == nil {
		return nil, errors.New("xkb: create context")
	}
	defer C.xkb_context_unref(ctx)

	source := C.CString(string(bytes.TrimRight(text, "\x00")))
	defer C.free(unsafe.Pointer(source))

	ptr := C.xkb_keymap_new_from_string(ctx, source, C.XKB_KEYMAP_FORMAT_TEXT_V1, C.XKB_KEYMAP_COMPILE_NO_FLAGS)
	if ptr == nil {
		return nil, errors.New("xkb: compile keymap")
	}

	keymap := &Keymap{ptr: ptr}
	runtime.SetFinalizer(keymap, func(k *Keymap) { C.xkb_keymap_unref(k.ptr) })
	return keymap, nil
}

// Keysym returns the XKB keysym for char. ok is false if it has none.
func Keysym(char rune) (keysym uint32, ok bool) {
	keysym = uint32(C.xkb_utf32_to_keysym(C.uint32_t(char)))
	return keysym, keysym != C.XKB_KEY_NoSymbol
}

// Key says how to type a character: press the key Code while Layout is active,
// holding the modifiers that select Level.
type Key struct {
	Code   uint32 // Linux input event code, such as KEY_A
	Level  uint32 // zero-based shift level
	Layout uint32 // zero-based layout index
}

// Find returns the key that types char. It searches the preferred layout first,
// so characters shared by several layouts don't cause a layout switch. ok is
// false if no layout can type char.
//
//	key, ok := keymap.Find('é', currentLayout)
func (k *Keymap) Find(char rune, preferred uint32) (key Key, ok bool) {
	defer runtime.KeepAlive(k)

	keysym, ok := Keysym(char)
	if !ok {
		return Key{}, false
	}

	// XKB keycodes are Linux event codes plus this offset.
	const evdevOffset = 8

	layoutCount := C.xkb_keymap_num_layouts(k.ptr)
	first, last := C.xkb_keymap_min_keycode(k.ptr), C.xkb_keymap_max_keycode(k.ptr)
	for i := range layoutCount {
		layout := (C.xkb_layout_index_t(preferred) + i) % layoutCount

		for code := first; code <= last; code++ {
			levelCount := C.xkb_keymap_num_levels_for_key(k.ptr, code, layout)

			for level := range levelCount {
				var syms *C.xkb_keysym_t
				symCount := C.xkb_keymap_key_get_syms_by_level(k.ptr, code, layout, level, &syms)

				for _, sym := range unsafe.Slice(syms, int(symCount)) {
					if uint32(sym) == keysym {
						return Key{Code: uint32(code) - evdevOffset, Level: uint32(level), Layout: uint32(layout)}, true
					}
				}
			}
		}
	}
	return Key{}, false
}
