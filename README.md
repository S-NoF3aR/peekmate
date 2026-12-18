# PeekMate

An animated character that sits on the Linux desktop, looks at the mouse
pointer, and switches animations on command, for example while a chatbot
is thinking or answering.

The character comes from a **sprite pack**: a folder with animated WebP
files and a `pack.json`. No art is included in this repository; see
[Sprite packs](#sprite-packs).

## Requirements

- Linux with a compositing desktop and a session D-Bus. It is developed and
  tested on x86-64.
- GTK 3 (3.22 or later), GLib/GIO, Cairo and `libwebpdemux`. On Fedora the
  `gtk3` and `libwebp` packages provide them.
- Optional: `libappindicator-gtk3` or `libayatana-appindicator-gtk3` for
  the tray icon.

The program loads these libraries at run time; it is built without cgo.

## Install

### Download

Each [release](https://github.com/S-NoF3aR/peekmate/releases) has ready-built
binaries for x86-64 (`amd64`) and 64-bit ARM (`arm64`, not tested yet).
Download the archive for your machine, check it against `checksums.txt`,
and put `peekmate` somewhere on your `PATH`:

```sh
tar xzf peekmate_*_linux_amd64.tar.gz
install -Dm755 peekmate_*_linux_amd64/peekmate ~/.local/bin/peekmate
```

### With Go

With Go 1.25 or later:

```sh
CGO_ENABLED=0 go install github.com/S-NoF3aR/peekmate@latest
```

This puts `peekmate` in `~/go/bin` (or `$GOBIN`); add that folder to your
`PATH` if it is not there already.

### From source

```sh
git clone https://github.com/S-NoF3aR/peekmate.git
cd peekmate
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o peekmate .
```

Go downloads the one dependency, `purego`, at the version pinned in
`go.mod`. That program finds its sprite pack at run time. To compile a
pack into the program instead, put it in `sprites/` and add `-tags builtin`:

```sh
CGO_ENABLED=0 go build -tags builtin -trimpath -ldflags="-s -w" -o peekmate .
```

Run the tests with `go test .`. The tests that need the sprite pack skip
when `sprites/` has none.

### Uninstall

Delete the `peekmate` binary and the files it creates:

```sh
rm -r ~/.config/peekmate ~/.cache/peekmate ~/.local/share/peekmate
rm -f ~/.local/share/applications/io.github.S_NoF3aR.PeekMate.desktop
```

## Getting started

PeekMate needs a character before it can show anything.

1. Put your animated WebP files, one per animation, in the folder PeekMate
   looks in by default:

   ```sh
   mkdir -p ~/.local/share/peekmate/pack
   cp *.webp ~/.local/share/peekmate/pack/
   ```

2. Set up the pack in the browser (see [Setting up a pack](#setting-up-a-pack)),
   then click **Save pack.json** and **Done**:

   ```sh
   peekmate setup ~/.local/share/peekmate/pack
   ```

3. Start it:

   ```sh
   peekmate
   ```

Drag the character where you want it, and right-click it for the menu.

## Run

```sh
./peekmate                   # the default pack
./peekmate --pack DIR        # a specific pack
./peekmate --pack DIR STATE  # ... starting in one of its states
./peekmate setup DIR         # build or edit the pack in DIR in the browser
./peekmate --version
```

Without `--pack`, PeekMate uses the pack compiled in with `-tags builtin`.
Otherwise it uses the first folder holding a `pack.json` among:

1. `sprites/` next to the executable
2. `~/.local/share/peekmate/pack`

Drag the character into place. Right-click it for the animations, three
sizes, click-through, the global shortcut, the speech bubble (still a test), and
Quit. Transparent pixels pass clicks through to the window underneath.

**Click through character** also makes the character itself ignore the
mouse. To get dragging back, untick it in the tray menu, press the global
shortcut, run `./peekmate unlock`, or launch again.

## Commands

From another terminal or from a bot's event handlers:

```sh
./peekmate thinking   # switch to a state of the running pack
./peekmate idle
./peekmate lock       # click-through on
./peekmate unlock     # click-through off
./peekmate status     # e.g. "thinking / draggable", or "stopped"
./peekmate quit
```

A state name launches PeekMate if it is not running. The other commands
only act on a running copy: when nothing is running, `lock` and `unlock`
exit with status 1, `status` prints `stopped` and `quit` does nothing.
A state stays active until the next command.

## Claude Code

The character can follow your [Claude Code](https://code.claude.com)
sessions: it thinks while Claude works, answers while Claude writes, and goes
back to idle when Claude is done, is interrupted, or waits for you to approve
something.

Put `peekmate` on your `PATH`, in `~/.local/bin` or in `~/go/bin`, then
install the plugin from inside Claude Code 2.1.335 or later:

```
/plugin install peekmate --marketplace S-NoF3aR/peekmate
```

Start PeekMate as usual. Sessions that were already open follow after
`/reload-plugins`.

- The plugin never starts PeekMate. When it is not running, nothing happens.
- With several sessions, the character shows the one that was active last.
- The pack needs a `thinking` state. Without `answering` it keeps thinking,
  and without `idle` it rests in its first state.
- A state you pick yourself stays until Claude Code's activity next changes.
- Only sessions on the same computer and desktop login are followed, not
  cloud sessions.
- The plugin passes on the kind of event and the session's ID over a socket in
  `$XDG_RUNTIME_DIR` that only you can open. Prompts are never passed on,
  replies only while the speech bubble is on, and nothing goes over the
  network.

### Speech bubble (test)

> **This is still a test.** The speech bubble may change or be removed in a
> later version. With several Claude Code sessions writing at the same time, it
> jumps between them and can lose text.

Right-click the character and turn on **Speech bubble for Claude Code (test)**
to see what Claude writes in a bubble next to it. It is off by default.

The bubble shows the last few lines of the reply as plain text, without code
blocks, and disappears after you had time to read it or when you send the next
prompt. The character shows its `answering` animation for as long as the bubble
is up, even when Claude has already moved on to the next step. Clicks pass
through it. It needs X11 or XWayland, which PeekMate uses whenever there is one.

## Tray icon and global shortcut

The tray menu has **Click through character**, **Global shortcut** and
**Quit**. The tray icon is a StatusNotifierItem: KDE, Waybar and most
panels show it. GNOME needs the AppIndicator extension:

```sh
gnome-extensions enable appindicatorsupport@rgcjonas.gmail.com
```

Without a tray library PeekMate starts without the icon.

**Global shortcut** is off by default. Turning it on asks the desktop's
GlobalShortcuts portal for a key that toggles click-through. Ctrl+Alt+O is
suggested, and the desktop lets you confirm or change it. The portal only
accepts applications that have a desktop file, so turning the shortcut on
writes a hidden one to
`~/.local/share/applications/io.github.S_NoF3aR.PeekMate.desktop`. The
setting is saved in `~/.config/peekmate/settings.json`.

## Sprite packs

### Setting up a pack

Put the animated WebP files in a folder, one per state, then run

```sh
./peekmate setup ~/my-character
```

This opens a page in your browser that walks through the pack:

1. **Animations**: one state per WebP file, with names, menu labels and order.
2. **Head**: fit an ellipse to the face and drag the neck lines.
3. **Eyes**: mark both eyes on each state's first frame and size them, then
   **Track the eyes**. PeekMate follows them through every frame of every
   state, finds the blinks, and stores the result as a per-frame track.
4. **Check**: scrub through each state, drag an eye back where tracking
   slipped, and mark frames with closed eyes on the timeline.
5. **Tray icon**: pick the square shown in the tray.
6. **Preview**: move the mouse and watch the character look at it.

**Save pack.json** writes the folder's `pack.json`; the version found at the
start is kept as `pack.json.bak`. The page is served only to this computer,
at an address with a random token, and stops with **Done** or Ctrl+C.

### The pack format

A pack is a folder with animated WebP files and a `pack.json`. Each frame
stays on screen for the duration stored in its WebP file. The pack is fixed
while PeekMate runs; quit it to switch packs. All coordinates are pixels on
the sprite canvas. The smallest useful `pack.json` is

```json
{
  "name": "My character",
  "width": 384,
  "height": 576,
  "states": [{ "name": "idle" }, { "name": "talking", "label": "Talking" }]
}
```

| Key | Meaning |
| --- | --- |
| `name`, `width`, `height` | Every WebP must have exactly this canvas size. |
| `states` | The first state is shown at launch. Names use lowercase letters, digits, `-` and `_`, and become the commands for that state. `file` defaults to `NAME.webp`, `label` (menu text) to the name. |
| `icon` | Optional `{"x", "y", "size"}` square of the first frame used as the tray icon. Default: around the face, or the top of the canvas. |
| `face` | Optional. Without it the character plays its animations but does not look at the pointer. |

The `face` section makes the head and eyes follow the pointer:

| Key | Meaning |
| --- | --- |
| `face.gaze_origin` | `[x, y]` the character looks from. Default: the head centre. |
| `face.head.center` | `[x, y]` centre of the face. |
| `face.head.radius` | `[x, y]` half the face's width and height. |
| `face.head.neck` | `[top, bottom]` rows where the head motion fades out, so everything below stays still. |
| `face.eyes` | Optional. Without it only the head turns. |
| `face.eyes.pivot` | `[x, y]` the `angle` curve rotates around. |
| `face.eyes.radius` | `[left, right]` horizontal radius of each eye. |
| `face.eyes.tilt` | Eye angle at rest, in radians. |
| `face.eyes.reach` | Optional `[x, y]` reach of the eye warp around each eye. |
| `face.eyes.shift` | Optional `[x, y]` pupil travel at full gaze. |
| `face.eyes.states` | Per state: `lid` (vertical eye radius) and where the eyes are on each frame, in one of two forms. `track`, which `peekmate setup` writes, has one `[left x, left y, right x, right y, roll, blink]` row per frame; roll is in radians and blink runs from 0 (open) to 1 (closed). Or, to write by hand: `centers` (`[[x, y], [x, y]]` at rest) and four curves that follow the motion drawn into the loop: `angle` (head roll, radians), `bob` (vertical pixels), `drift` (horizontal pixels) and `blink`. States without an entry keep their eyes still. |

A curve is `{"offset": c, "waves": [[amp, cycles, phase]], "pulses":
[[amp, a, b, c, d]]}`, all optional, as a function of the loop position
*p* from 0 to 1: `offset + amp·sin(2π·cycles·p + phase)` for each wave,
plus `amp·smoothstep(a, b, p)·(1 − smoothstep(c, d, p))` for each pulse.
A blink is a short pulse; a lean is a long one.

## Mouse and window behaviour

The eyes glance first and the head follows. X11 and XWayland supply
window-relative pointer positions. On Hyprland PeekMate also reads the
compositor's cursor position and normalises it against its window. Other
Wayland desktops may limit tracking while the pointer is over a native
Wayland window.

PeekMate prefers XWayland when `DISPLAY` is set. The window is titled
PeekMate, and the compositor controls stacking: a Hyprland float rule can
place it above a tiled browser. On a native Wayland backend,
Shift + right-click opens the compositor's window menu.

## Source

| File | Contents |
| --- | --- |
| `main.go` | Command handling and single-instance registration |
| `window.go` | Transparent GTK window, menus, rendering and input regions |
| `animation.go` | WebP playback and frame timing |
| `face.go` | Head and eye warp that follows the pointer |
| `pack.go` | Sprite pack loading and validation |
| `track.go` | Eye tracking through every frame |
| `setup.go`, `setup.html` | `peekmate setup`: the local server and its page |
| `builtin_*.go` | The optional compiled-in pack (`-tags builtin`) |
| `pointer.go` | Cursor tracking, smoothing and Hyprland IPC |
| `tray.go` | Tray icon through libappindicator |
| `shortcut.go` | Global shortcut through the desktop portal |
| `settings.go` | Saved settings |
| `claude.go` | Following Claude Code sessions, and the hook command that reports them |
| `speech.go`, `bubble.go` | The text for the speech bubble, and its window |
| `claude-plugin/`, `.claude-plugin/` | The Claude Code plugin and the marketplace file that lists it |
| `version.go` | `--version`, from the build info or `-ldflags -X main.version` |
| `native_linux.go` | Bindings for the native library functions used |
| `sprites/` | The default pack (not in git); `-tags builtin` embeds it |
| `.github/workflows/release.yml` | Builds and publishes a release when a `v*` tag is pushed |

## Releasing

Tag a commit with a [semantic version](https://semver.org) and push the tag:

```sh
git tag v0.1.1
git push origin v0.1.1
```

The tag must be on a commit that is already on `main`; otherwise the
workflow stops. It then tests the code, builds both binaries with the
version set, and publishes them with checksums. The release notes list the
subject line of every commit since the previous tag, so write subjects that
make sense to someone reading the release.

## Licence

MIT, see [LICENSE](LICENSE). The purego library is under its own licence
(Apache 2.0). Sprite art is
not part of this repository and is not covered by this licence.
