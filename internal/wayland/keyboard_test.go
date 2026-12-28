package wayland

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"
)

// compositor is the server end of a connection made by OpenKeyboard.
type compositor struct {
	t *testing.T
	*conn
}

// serve accepts one connection in the background and hands it to script. The
// returned channel is closed when script returns.
func serve(t *testing.T, script func(c compositor)) (done chan struct{}) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "wayland")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	t.Setenv("WAYLAND_DISPLAY", path)

	done = make(chan struct{})
	go func() {
		defer close(done)
		socket, err := listener.AcceptUnix()
		if err != nil {
			t.Error(err)
			return
		}
		defer socket.Close()

		script(compositor{t: t, conn: &conn{socket: socket}})
	}()
	return done
}

// receive reads a request and checks its target and opcode.
func (c compositor) receive(object, opcode uint32) event {
	request, err := c.next()
	if err != nil {
		c.t.Errorf("read request: %v", err)
		return event{}
	}

	if request.object != object || request.opcode != opcode {
		c.t.Errorf("got request %d on object %d, want %d on %d", request.opcode, request.object, opcode, object)
	}
	return request
}

func (c compositor) emit(object, opcode uint32, args ...any) {
	if err := c.send(object, opcode, args...); err != nil {
		c.t.Errorf("send event: %v", err)
	}
}

func (c compositor) emitKeymap(keyboard uint32, text string) {
	path := filepath.Join(c.t.TempDir(), "keymap")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		c.t.Error(err)
		return
	}
	file, err := os.Open(path)
	if err != nil {
		c.t.Error(err)
		return
	}
	defer file.Close()

	msg := encode(keyboard, keyboardKeymap, uint32(keymapFormatText), uint32(len(text)))
	if _, _, err := c.socket.WriteMsgUnix(msg, syscall.UnixRights(int(file.Fd())), nil); err != nil {
		c.t.Error(err)
	}
}

// Object IDs in the order that OpenKeyboard allocates them when the seat is
// announced before Fake Input.
const (
	registryID  = 2
	firstSyncID = 3
	seatID      = 4
	fakeInputID = 5
)

func TestOpenKeyboard(t *testing.T) {
	t.Run("returns the keymap and sends keys in order", func(t *testing.T) {
		const keymapText = "keymap text\x00"
		var keys [][2]uint32
		done := serve(t, func(c compositor) {
			c.receive(displayID, displayGetRegistry)
			c.receive(displayID, displaySync)
			c.emit(registryID, registryGlobal, uint32(1), "wl_seat", uint32(9))
			c.emit(registryID, registryGlobal, uint32(2), "org_kde_kwin_fake_input", uint32(6))
			c.emit(firstSyncID, callbackDone, uint32(0))

			c.receive(registryID, registryBind)
			c.receive(registryID, registryBind)
			c.receive(fakeInputID, fakeInputAuthenticate)
			c.emit(seatID, seatCapabilities, uint32(seatCapabilityKeyboard))

			getKeyboard := c.receive(seatID, seatGetKeyboard)
			seatKeyboard := getKeyboard.uint32()
			c.emitKeymap(seatKeyboard, keymapText)

			for _, opcode := range []uint32{fakeInputKeyboardKey, fakeInputKeyboardKey, fakeInputKeysym, fakeInputKeysym} {
				request := c.receive(fakeInputID, opcode)
				keys = append(keys, [2]uint32{request.uint32(), request.uint32()})
			}
			sync := c.receive(displayID, displaySync)
			callback := sync.uint32()
			c.emit(callback, callbackDone, uint32(0))
		})

		keyboard, err := OpenKeyboard(time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer keyboard.Close()
		err = errors.Join(
			keyboard.Press(30), keyboard.Release(30),
			keyboard.PressKeysym(0xaa9), keyboard.ReleaseKeysym(0xaa9),
			keyboard.Sync(),
		)
		if err != nil {
			t.Fatal(err)
		}
		<-done

		if got := string(keyboard.Keymap()); got != keymapText {
			t.Errorf("Keymap() = %q, want %q", got, keymapText)
		}
		if want := [][2]uint32{{30, keyPressed}, {30, keyReleased}, {0xaa9, keyPressed}, {0xaa9, keyReleased}}; !slices.Equal(keys, want) {
			t.Errorf("compositor received keys %v, want %v", keys, want)
		}
	})

	for _, test := range []struct {
		name              string
		offered, wantBind uint32
		wantKeysyms       bool
	}{
		{"uses an older Fake Input without keysyms", 5, 5, false},
		{"caps a newer Fake Input at the version it knows", 7, 6, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			const fakeInputID = 4 // no seat comes first here
			done := serve(t, func(c compositor) {
				c.receive(displayID, displayGetRegistry)
				c.receive(displayID, displaySync)
				c.emit(registryID, registryGlobal, uint32(1), "org_kde_kwin_fake_input", test.offered)

				bind := c.receive(registryID, registryBind)
				bind.uint32()
				bind.string()
				if version := bind.uint32(); version != test.wantBind {
					t.Errorf("bound version %d, want %d", version, test.wantBind)
				}
				c.receive(fakeInputID, fakeInputAuthenticate)

				c.emit(registryID, registryGlobal, uint32(2), "wl_seat", uint32(9))
				c.receive(registryID, registryBind)
				c.emit(fakeInputID+1, seatCapabilities, uint32(seatCapabilityKeyboard))
				getKeyboard := c.receive(fakeInputID+1, seatGetKeyboard)
				c.emitKeymap(getKeyboard.uint32(), "keymap\x00")
				c.emit(firstSyncID, callbackDone, uint32(0))
			})

			keyboard, err := OpenKeyboard(time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer keyboard.Close()
			<-done

			if got := keyboard.HasKeysyms(); got != test.wantKeysyms {
				t.Errorf("HasKeysyms() = %v, want %v", got, test.wantKeysyms)
			}
		})
	}

	t.Run("reports a compositor without Fake Input", func(t *testing.T) {
		done := serve(t, func(c compositor) {
			c.receive(displayID, displayGetRegistry)
			c.receive(displayID, displaySync)
			c.emit(firstSyncID, callbackDone, uint32(0))
		})

		_, err := OpenKeyboard(time.Second)
		<-done

		if !errors.Is(err, ErrNoFakeInput) {
			t.Errorf("OpenKeyboard error = %v, want ErrNoFakeInput", err)
		}
	})

	t.Run("gives up when the compositor does not answer", func(t *testing.T) {
		stop := make(chan struct{})
		done := serve(t, func(compositor) { <-stop })

		_, err := OpenKeyboard(20 * time.Millisecond)
		close(stop)
		<-done

		if !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Errorf("OpenKeyboard error = %v, want a timeout", err)
		}
	})

	t.Run("reports protocol errors", func(t *testing.T) {
		done := serve(t, func(c compositor) {
			c.receive(displayID, displayGetRegistry)
			c.receive(displayID, displaySync)
			c.emit(displayID, displayError, uint32(1), uint32(3), "bad request")
		})

		_, err := OpenKeyboard(time.Second)
		<-done

		const want = "set up virtual keyboard: protocol error 3 on object 1: bad request"
		if err == nil || err.Error() != want {
			t.Errorf("OpenKeyboard error = %v, want %q", err, want)
		}
	})
}
