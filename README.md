# ARAM Networkd

`aram-networkd` hosts virtual handset identities, SMS mailboxes, game rankings, and game socket services on one HTTP listener. Start it from this repository with Go installed.

```sh
go run ./cmd/aram-networkd -listen 127.0.0.1:17840 -db aram-rankings.json
```

Set `ARAM_NETWORK_SERVER=http://127.0.0.1:17840` when launching the emulator. Give each player a different `ARAM_NETWORK_NUMBER` of 1–12 digits. A client that omits the number receives the server's default, configurable with `-number`. The server opens databases previously written by `aram-rankd`.

`GET /v1/handset` returns the virtual subscriber number as plain text. One optional `number` query parameter selects a client number. The emulator uses the negotiated number for its LGT handset and shared rankings. The original ranking API remains under `/v1/<game-host>/<game-path>`.

## Virtual services

| Service | Game-facing behavior |
| --- | --- |
| Handset identity | The emulator negotiates a virtual phone number with the daemon and delivers LGT Raptor callbacks on the guest frame clock. |
| Rankings | Welusia and Priston Tale use their original game requests. A single daemon shares and persists the board across emulator sessions. |
| Virtual SMS | Explicit send and receive actions exchange raw guest message bytes between two virtual numbers. The mailbox survives daemon restarts. |
| Carrier messages | `POST /v1/carrier` returns the modeled LGT WIPI carrier response. |
| Game sockets | `POST /v1/socket` handles modeled KTF GPANG authentication and purchase acknowledgments, DragonEyes and Snowboard exchanges. These purchases affect the emulated game. |
| Local content | Funter file responses use the handset's own files. The file contents stay in the emulator. |

The root Go package provides the embedded LGT carrier backend. The `protocol` package owns game request parsing and responses. The `server` package hosts the HTTP daemon. The `client` package negotiates identities, exchanges requests, and routes explicitly mapped HTTP origins or TCP destinations to a replacement server. Each package can be built from this checkout with the Go standard library.

The emulator owns guest sockets, callback timing, replay and save states. Without a configured server it can call the same protocol handlers in process. See [the Raptor protocol notes](docs/protocol.md) for the guest ordinal map.

## Virtual SMS

Use a different `ARAM_NETWORK_NUMBER` for each handset. The client posts to `/v1/sms/send`, `/v1/sms/peek`, and `/v1/sms/ack`. A send includes a unique 32-character lowercase hexadecimal ID, the destination number, and 1 to 255 raw body bytes. Peek returns the oldest waiting message for that number. The recipient acknowledges it after storing it in its emulated inbox.

The daemon saves mailboxes next to the ranking database in `<db>.sms.json`. It holds up to 64 pending messages per number and 1,024 in total. Retries with the same ID and contents are idempotent while pending and across the most recent 16,384 acknowledgments. Use one server process per database path. Virtual numbers identify routing destinations. Anyone with access to the listener can select a number.

## Development

```sh
go test ./...
go vet ./...
```
