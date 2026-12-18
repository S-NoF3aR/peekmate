# Working on PeekMate

Instructions for AI agents and other automated contributors. Read this
before changing anything. The user-facing documentation is `README.md`;
keep it in step with the code.

## What this is

PeekMate is an animated desktop character for Linux: a transparent GTK 3
window that plays animated WebP sprites, warps the head and eyes toward the
mouse, and switches animations on command. It is one Go `main` package at
the top of the repository. The module path is `github.com/S-NoF3aR/peekmate`.

- No cgo. GTK, GDK, GLib, GIO, Cairo, libwebp and libappindicator are
  opened at run time with `purego` (`native_linux.go`). A new native
  function needs a binding there with the exact C signature; a wrong
  signature crashes at run time, not at build time.
- GTK owns the main thread (`runtime.LockOSThread` in `main.go`). Only call
  GTK from that thread; other goroutines must hand work back to it.
- Single instance through GApplication on D-Bus. A second `peekmate`
  forwards its command to the running copy.
- The character is a **sprite pack**: a folder with animated WebPs and a
  `pack.json` (`pack.go`). `peekmate setup DIR` edits one in the browser
  (`setup.go`, `setup.html`, `track.go`).
- `peekmate claude-hook` is run by the Claude Code plugin in
  `claude-plugin/` on every session event, and Claude Code waits for it. Keep
  it fast (no GTK), silent and always successful, and never forward prompts
  or tool data. Replies are forwarded only while the speech bubble is on.
  Raise the version in `plugin.json` when the plugin changes, or installed
  copies do not update.

`README.md` has a table of what each file does.

## Hard rules

- **Never commit art.** No images of any format, no WebPs, no `pack.json`,
  nothing under `sprites/`. The `.gitignore` covers these; do not weaken
  it, and do not add test fixtures that contain character art. Tests that
  need a pack load `sprites/` at run time and skip when it is missing.
- **No personal information** in code, docs, tests or commit messages: no
  real names, email addresses, home-directory paths or machine details.
  The public identity is the GitHub handle `S-NoF3aR`.
- **Do not commit `vendor/`.** Dependencies are pinned by `go.mod` and
  `go.sum`.
- **Keep the app ID** `io.github.S_NoF3aR.PeekMate` (`main.go`). The D-Bus
  name, the desktop file and the user's saved global-shortcut binding
  depend on it.
- **Keep `pack.json` compatible.** Existing packs must keep loading. The
  loader rejects unknown fields, so a new field must be added to the
  structs in `pack.go`, validated in `check()`, documented in the README's
  pack format tables, and given a default that keeps old packs unchanged.
- Do not commit, tag, push or publish a release unless the user asks.

## Build and check

```sh
CGO_ENABLED=0 go build -trimpath -o peekmate .
gofmt -l .                      # must print nothing (ignore vendor/)
go vet . && go vet -tags builtin .
go test .                       # pack tests skip without sprites/
```

Run all four before reporting a change as done. `-tags builtin` only builds
when `sprites/` holds a pack.

### Running the app during development

- The user may have their own PeekMate running. Because of the single
  instance, starting another one forwards to theirs. Run test copies on a
  private bus **and** with a private runtime directory:
  `XDG_RUNTIME_DIR=$(mktemp -d) dbus-run-session -- ./peekmate --pack DIR`.
  With the real directory, the private bus can start a second document
  portal there. When it exits, the user's `/run/user/UID/doc` mount can go
  with it, and no Flatpak app starts until `xdg-document-portal` restarts.
- `peekmate setup` opens the browser with `xdg-open`. For automated tests,
  put a dummy `xdg-open` first on `PATH` and talk to the printed URL.
- The global shortcut needs the user to confirm a desktop dialog; it cannot
  be tested unattended. Say so instead of claiming it works.
- Report honestly what was tested by running it and what was only built.

## Code style

- Comments explain **why** and the non-obvious: units, coordinate spaces,
  ownership of native memory, GTK threading, magic numbers. Do not restate
  what the code says. Every top-level function and type gets a doc comment
  starting with its name.
- Free native memory the way the C library expects (`g_object_unref`,
  `cairo_*_destroy`, `g_free`); note in a comment who owns a pointer when it
  is not obvious.
- New dependencies need a strong reason. The goal is a single static Go
  binary that loads system libraries at run time.

## Commits

The release notes are built from commit subjects: every commit since the
previous tag becomes one line of the notes (`.github/workflows/release.yml`).
Write each subject for someone reading the release, not for yourself.

- **Subject**: imperative, capitalised, no trailing period, at most 72
  characters, saying what changed for the user.
  - Good: `Add a "Choose sprite pack…" entry to the tray menu`
  - Good: `Fix eyes jumping during blinks in short animations`
  - Good: `Speed up input-region updates by about 10×`
  - Bad: `fix`, `wip`, `update window.go`, `refactor stuff`, `address review`
- **Body** (after a blank line, wrapped at 72): why the change was made,
  what the user notices, anything surprising, and how it was tested. Name
  breaking changes explicitly, e.g. `Breaking: pack.json field "eyes" was
  renamed to ...`.
- **One logical change per commit.** Do not mix a feature with unrelated
  formatting or a refactor; the notes should read as a clean list.
- Internal-only changes (tests, CI, refactors) still need a clear subject,
  e.g. `Test eye tracking against the hand-tuned rig`.
- Do not mention AI tools or agents in the subject.

## Releases

- Versions are semantic-version tags with a leading `v` and all three
  numbers: `v0.1.0`. Go ignores short forms such as `v1`. PeekMate is in
  beta: stay on `v0.x` while the pack format may still change. A `v2` or
  later would require the module path to end in `/v2`; avoid it.
- Pushing a `v*` tag runs `.github/workflows/release.yml`: stop unless
  the tagged commit is on `main`, vet, test, build linux/amd64 and
  linux/arm64, package with README and LICENSE, write `checksums.txt`, and
  publish the release with the commit list as notes.
- `peekmate --version` comes from `version.go`: the `-X main.version`
  linker flag if set, otherwise the Go build info.
- Before suggesting a tag, check that the README matches the code and that
  the commits since the last tag read well as release notes.
