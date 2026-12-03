# ARAM Networkd

`aram-networkd` provides virtual handset identities, SMS mailboxes, game rankings and game socket services. ARAM desktop and Android run the service inside the emulator by default. On one computer, launch ARAM twice to share a network and find each number under **Tools → My Virtual Number**.

For a standalone server shared over a LAN, run the following command and set `-listen` to the chosen host address. The loopback default serves clients on the same computer.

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

The root Go package provides the embedded LGT carrier backend. The `protocol` package owns game request parsing and responses. The `server` package hosts the HTTP daemon. The `client` package negotiates identities, exchanges requests, and routes explicitly mapped HTTP origins or TCP destinations to a replacement server. The `desktop` package reserves a local handset number and coordinates shared on-disk stores across native app processes.

The emulator owns guest sockets, callback timing, replay and save states. Native apps use an embedded client transport that calls the handlers directly. See [the Raptor protocol notes](docs/protocol.md) for the guest ordinal map.

## Virtual SMS

The native app assigns a number to each open handset. Set a different `ARAM_NETWORK_NUMBER` per player when connecting to a standalone server. The client posts to `/v1/sms/send`, `/v1/sms/peek`, and `/v1/sms/ack`. A send includes a unique 32-character lowercase hexadecimal ID, the destination number, and 1 to 255 raw body bytes. Peek returns the oldest waiting message for that number. The recipient acknowledges it after storing it in its emulated inbox.

The daemon saves mailboxes next to the ranking database in `<db>.sms.json`. It holds up to 64 pending messages per number and 1,024 in total. Retries with the same ID and contents are idempotent while pending and across the most recent 16,384 acknowledgments. Keep older standalone daemon versions on a separate database path when using the built-in service. Virtual numbers identify routing destinations. Anyone with access to the listener can select a number.

## Development

```sh
go test ./...
go vet ./...
```
