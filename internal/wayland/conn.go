package wayland

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
)

// conn exchanges Wayland messages over the compositor's socket. Messages are a
// target object ID, a word holding the size and opcode, then the arguments.
type conn struct {
	socket *net.UnixConn
	unread []byte
	fds    []int
	lastID uint32
}

func dial() (*conn, error) {
	path := os.Getenv("WAYLAND_DISPLAY")
	if path == "" {
		path = "wayland-0"
	}
	if !filepath.IsAbs(path) {
		runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
		if runtimeDir == "" {
			return nil, errors.New("XDG_RUNTIME_DIR is not set")
		}
		path = filepath.Join(runtimeDir, path)
	}

	socket, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}

	return &conn{socket: socket, lastID: displayID}, nil
}

func (c *conn) newID() uint32 {
	c.lastID++
	return c.lastID
}

func (c *conn) send(object, opcode uint32, args ...any) error {
	_, err := c.socket.Write(encode(object, opcode, args...))
	return err
}

// encode builds one message. Arguments are uint32 or string.
func encode(object, opcode uint32, args ...any) []byte {
	msg := make([]byte, headerSize)
	for _, arg := range args {
		switch arg := arg.(type) {
		case uint32:
			msg = binary.NativeEndian.AppendUint32(msg, arg)
		case string:
			msg = binary.NativeEndian.AppendUint32(msg, uint32(len(arg)+1))
			msg = append(msg, arg...)
			msg = append(msg, make([]byte, padded(len(arg)+1)-len(arg))...)
		default:
			panic(fmt.Sprintf("wayland: unsupported argument type %T", arg))
		}
	}
	binary.NativeEndian.PutUint32(msg, object)
	binary.NativeEndian.PutUint32(msg[4:], uint32(len(msg))<<16|opcode)
	return msg
}

const headerSize = 8

// padded rounds a string or array length up to a 32-bit boundary.
func padded(size int) int {
	return (size + 3) &^ 3
}

// event holds a received message. Decode its arguments in order, then check err.
type event struct {
	object, opcode uint32
	args           []byte
	err            error // first decoding failure
}

// next blocks until the compositor sends an event.
func (c *conn) next() (event, error) {
	for {
		if len(c.unread) >= headerSize {
			sizeAndOpcode := binary.NativeEndian.Uint32(c.unread[4:])
			size := int(sizeAndOpcode >> 16)
			if size < headerSize {
				return event{}, errMalformed
			}

			if len(c.unread) >= size {
				ev := event{
					object: binary.NativeEndian.Uint32(c.unread),
					opcode: sizeAndOpcode & 0xffff,
					args:   c.unread[headerSize:size],
				}
				c.unread = c.unread[size:]
				return ev, nil
			}
		}

		if err := c.fill(); err != nil {
			return event{}, err
		}
	}
}

var errMalformed = errors.New("malformed event")

// fill reads more bytes, and any file descriptors sent with them.
func (c *conn) fill() error {
	data := make([]byte, 4096)
	control := make([]byte, syscall.CmsgSpace(28*4)) // libwayland sends at most 28 at once
	n, controlLen, _, _, err := c.socket.ReadMsgUnix(data, control)
	if err != nil {
		return err
	}
	if n == 0 {
		return errors.New("compositor closed the connection")
	}
	c.unread = append(c.unread, data[:n]...)

	messages, err := syscall.ParseSocketControlMessage(control[:controlLen])
	if err != nil {
		return err
	}
	for _, message := range messages {
		fds, err := syscall.ParseUnixRights(&message)
		if err != nil {
			return err
		}
		c.fds = append(c.fds, fds...)
	}
	return nil
}

// takeFD returns the oldest file descriptor received and not yet taken.
func (c *conn) takeFD() (int, error) {
	if len(c.fds) == 0 {
		return 0, errors.New("event is missing its file descriptor")
	}

	fd := c.fds[0]
	c.fds = c.fds[1:]
	return fd, nil
}

func (c *conn) close() error {
	for _, fd := range c.fds {
		syscall.Close(fd)
	}
	return c.socket.Close()
}

// uint32 removes and returns the next argument.
func (e *event) uint32() uint32 {
	if len(e.args) < 4 {
		e.err = errMalformed
		return 0
	}

	value := binary.NativeEndian.Uint32(e.args)
	e.args = e.args[4:]
	return value
}

// string removes and returns the next argument.
func (e *event) string() string {
	size := e.uint32()
	if size == 0 || int64(size) > int64(len(e.args)) || padded(int(size)) > len(e.args) {
		e.err = errMalformed
		return ""
	}

	value := string(e.args[:size-1])
	e.args = e.args[padded(int(size)):]
	return value
}
