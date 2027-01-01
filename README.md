# autodoc-rdp

A remote desktop beside your page: a plugin for [AutoDoc](https://github.com/yongjohnlee80/autodoc) that shows a
Linux or Windows desktop in a card.

**Nothing to install yet.** The client is being built; the card comes after it.

| Folder | What it is |
|---|---|
| `remote/` | The client, a Go module of its own. It knows nothing of AutoDoc, so another program can use it. |
| `remote/rdp/` | RDP behind that client's interface, on [gordp](https://github.com/casvisor/gordp). |

## Tests

```sh
cd remote && go test -race ./...   # needs nothing else
remote/rdp/testdata/xrdp/run.sh    # the client against a real xrdp, in a container; needs Docker
```

## License

Apache License 2.0. See [LICENSE](LICENSE).
