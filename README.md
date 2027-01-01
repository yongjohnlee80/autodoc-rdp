# autodoc-rdp

A remote desktop beside your page: a plugin for [AutoDoc](https://github.com/yongjohnlee80/autodoc) that shows a
Linux or Windows desktop in a card.

**Not released yet.** It needs an AutoDoc with plugin protocol 13, which comes after v0.3.22.

- A list of connections, and the desktop of the one that is open, as large as the card. F11 gives it the whole window.
- At the desktop every key goes there, Esc too. F6 brings the keyboard back to AutoDoc. Ctrl+Alt+Del and Super are in
  the menu above the picture.
- What you copied here is pasted there with Ctrl+V. What you copy there is on your clipboard here while you are at that
  desktop, and not otherwise.
- A machine is asked about before the first password goes to it, and gets none once its certificate has changed.
- No password is kept. It is asked for, or printed by a command of yours, such as `pass show rdp/office`.
- A line that is lost is tried again by itself. What ran there goes on.

It runs in AutoDoc on Linux, in its window or in a terminal that shows pictures. The other machine has Windows, or Linux
with xrdp. Letters are typed as a US keyboard has them, and composed (Korean, Japanese, Chinese) by the other machine's
own input method. There is no sound yet.

| Folder | What it is |
|---|---|
| `cmd/autodoc-rdp/`, `plugin.toml` | The plugin, as AutoDoc starts it. |
| `internal/card/` | The card: the form, the one attempt to connect, and what the user does at the desktop. |
| `internal/screen/` | Its pixels: the picture, the line and the menu above it. |
| `internal/hands/`, `keys/` | The keys, pastes and the pointer, in the order they were done. |
| `internal/store/`, `secret/` | The connections and the known machines; the command that prints a password. |
| `remote/` | The client, a Go module of its own. It knows nothing of AutoDoc, so another program can use it. |
| `remote/rdp/` | RDP behind that client's interface, on [gordp](https://github.com/casvisor/gordp). |

## What it keeps

| What | Where |
|---|---|
| Your connections | `~/.config/autodoc-rdp/connections.toml`. You may edit it. A file that others can change is refused, as it names commands to run. |
| The certificates you agreed to | `~/.local/state/autodoc-rdp/known.toml` |

## Tests

```sh
go test -race ./...                       # the card, driven as AutoDoc drives it; needs nothing else
(cd remote && go test -race ./...)        # the client
remote/rdp/testdata/xrdp/run.sh           # the client against a real xrdp, in a container; needs Docker
```

Until the AutoDoc with protocol 13 is released, the card is built against a checkout of it: `go work init . ./remote
<the checkout>`.

## License

Apache License 2.0. See [LICENSE](LICENSE).
