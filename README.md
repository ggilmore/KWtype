# KWtype

A cli tool that provides virtual keyboard input on KDE Plasma Wayland.

KWtype uses a privileged wayland protocol implemented only by KWin ([Fake Input](https://wayland.app/protocols/kde-fake-input)).

There are two versions with the same options: Go (`cmd/`, `internal/`) and the original C++ (`src/`). Install one of them.

## Go version

Needs Go, a C compiler and xkbcommon. If your Go is older than 1.27.5, `install.sh` has it download that release. On Fedora:

```
sudo dnf install golang gcc pkgconf-pkg-config libxkbcommon-devel
./install.sh
```

This installs `~/.local/bin/kwtype` and its desktop file, replacing any `kwtype` already there. Set `PREFIX` to install elsewhere. Don't run it with `sudo`.

KWin only accepts keys from programs whose desktop file asks for access and names their exact path. A `kwtype` that is moved, or run straight from the build directory, is refused.

Run the tests with `go test ./...`.

## C++ version

Needs a C++ compiler (GCC/Clang), Meson, Qt6, KWayland and xkbcommon.

```
meson setup --buildtype=release build
meson install -C build
```

## Usage

Run the following command:

```
kwtype <text>
```

To try it, run this and focus a text field within three seconds:

```
sleep 3; kwtype "KWtype works on KDE Wayland"
```

Some characters are on no configured layout, such as curly quotes, long dashes and emoji on a US layout. The Go version sends these directly if KWin supports it (Fake Input version 6, as in Plasma 6.6). Otherwise, and always in the C++ version, they are entered as Ctrl+Shift+U and a hexadecimal code. Applications that don't support this show the code instead.

### With Handy

In [Handy](https://github.com/cjpais/Handy)'s Advanced settings, set the paste method to Direct, the typing tool to kwtype and the overlay to None. Restart Handy if it was running during installation.
