# autodoc-rdp

A remote desktop beside your page: a plugin for [AutoDoc](https://github.com/yongjohnlee80/autodoc) that shows a
Linux or Windows desktop in a card.

It needs AutoDoc v0.3.23 or newer, the first with plugin protocol 13.

- A list of connections, and the desktop of the one that is open, as large as the card. F11 gives it the whole window.
- At the desktop every key goes there, Esc too. F6 brings the keyboard back to AutoDoc. Ctrl+Alt+Del and Super are in
  the menu above the picture.
- What you copied here is pasted there with Ctrl+V. What you copy there is on your clipboard here while you are at that
  desktop, and not otherwise.
- You hear what plays there, also while the card is hidden. **Sound: on** above the picture turns it off, and it stays off
  for that machine until you turn it on again. Your microphone is never sent.
- A machine is asked about before the first password goes to it, and gets none once its certificate has changed.
- No password is kept. It is asked for, or printed by a command of yours, such as `pass show rdp/office`.
- A line that is lost is tried again by itself. What ran there goes on.

It runs in AutoDoc on Linux, in its window or in a terminal that shows pictures. The other machine has Windows, or Linux
with xrdp. It is used with Ubuntu 26.04's xrdp and with Windows. Letters are typed as a US keyboard has them, and
composed (Korean, Japanese, Chinese) by the other machine's own input method.

For the sound this machine needs one of `pw-cat` (PipeWire), `paplay` (PulseAudio) and `aplay` (ALSA), which most have.
Windows sends its sound by itself. A Linux machine needs PipeWire and its module for xrdp; on Ubuntu 26.04:

```sh
sudo apt install pipewire pipewire-pulse wireplumber pipewire-module-xrdp   # there, and then sign in again
```

The line above the picture has no button for the sound when the other machine offers none.

In a terminal two things are different. Ctrl+V pastes only where the terminal lets a program read the clipboard, which
Ghostty, for one, asks about first; the terminal's own paste always works. And AutoDoc's menus and notices are behind the
desktop's picture there.

## Install

In AutoDoc: **Plugins › Add from a git URL…**, then `https://github.com/yongjohnlee80/autodoc-rdp`. AutoDoc shows the build
and the command, and asks before anything runs. It needs git and Go 1.26 or newer. **Plugins › Manage plugins…** updates it
or removes it.

It asks for every key and for the clipboard as you paste, and AutoDoc says so as it asks. It runs as you, as every plugin.

## The code

| Folder | What it is |
|---|---|
| `cmd/autodoc-rdp/`, `plugin.toml` | The plugin, as AutoDoc starts it. |
| `internal/card/` | The card: the form, the one attempt to connect, and what the user does at the desktop. |
| `internal/screen/` | Its pixels: the picture, the line and the menu above it. |
| `internal/hands/`, `keys/` | The keys, pastes and the pointer, in the order they were done. |
| `internal/sound/` | The sound, handed to a program that plays it. |
| `internal/store/`, `secret/` | The connections and the known machines; the command that prints a password. |
| `remote/` | The client, a Go module of its own. It knows nothing of AutoDoc, so another program can use it. |
| `remote/rdp/` | RDP behind that client's interface, on [gordp](https://github.com/casvisor/gordp): [a copy](https://github.com/yongjohnlee80/gordp/tree/autodoc) with two changes that were offered to it, one [for the sound](https://github.com/casvisor/gordp/pull/1) and one that [bounds its memory](https://github.com/casvisor/gordp/pull/2). A program that uses `remote` needs the `replace` line of `go.mod` too. |

## What it keeps

| What | Where |
|---|---|
| Your connections | `~/.config/autodoc-rdp/connections.toml`. You may edit it. It names commands to run, so it is refused when it, or its folder, belongs to another user or can be changed by others. |
| The certificates you agreed to, and where you turned the sound off | `~/.local/state/autodoc-rdp/known.toml` |

## Tests

```sh
go test -race ./...                       # the card, driven as AutoDoc drives it; needs nothing else
(cd remote && go test -race ./...)        # the client
remote/rdp/testdata/xrdp/run.sh           # the client against a real xrdp, in a container; needs Docker
```

## License

Apache License 2.0. See [LICENSE](LICENSE).
