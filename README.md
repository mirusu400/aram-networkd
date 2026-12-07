# ARAM Networkd

`aram-networkd` provides virtual handset identities, SMS mailboxes, game rankings and game socket services. ARAM desktop and Android run the service inside the emulator by default. On one computer, launch ARAM twice to share a network and find each number under **Tools → My Virtual Number**.

In the app, open **Tools → Handset Profiles** before opening a game. Give the current handset a name to keep its number. On a later launch, choose the saved profile to receive messages sent while it was offline. An ordinary launch uses a temporary number and skips saved numbers. To start with an existing profile selected, set `ARAM_NETWORK_PROFILE` to its name. Explicit `ARAM_NETWORK_NUMBER` or `ARAM_NETWORK_SERVER` settings take precedence.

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
| Rankings | Welusia and Priston Tale use their original game requests. 검정고무신 청소시간 opens its three difficulty boards in ARAM's handset browser. KTF KartRider Racing, Ragnarok Thief and Kafra Quest report and retrieve scores over BREW datagrams. The server keeps personal bests across restarts. |
| Nurse Tycoon 2 | LGT Raptor handsets can top up virtual 꽁 and send it to another handset. The game keeps its balance and the server stores undelivered gifts and delivery receipts in `<ranking-db>.nurse.json`. |
| Virtual SMS | Explicit send and receive actions exchange raw guest message bytes between two virtual numbers. The mailbox survives daemon restarts. |
| Carrier messages | `POST /v1/carrier` returns the modeled LGT WIPI carrier response. |
| Game sockets | `POST /v1/socket` handles KTF GPANG authentication, virtual purchases, and the DragonEyes and Snowboard exchanges. KTF Demon Hunter keeps a separate KOIN balance for each virtual handset. |
| KTF BREW Jinjja Janggi | Two handsets can read the bulletin, enter a shared room, pick their formations, and play a match. The lobby and leaderboard show player records. |
| KTF BREW Heroes Lore | The game signs in with its virtual handset number and opens the network warehouse. Gold balances, deposited items and their warehouse IDs persist in `<ranking-db>.hero.json`. |
| Local content | Funter file responses use the handset's own files. The file contents stay in the emulator. |

The root Go package provides the embedded LGT carrier backend. The `protocol` package owns game request parsing and responses. The `server` package hosts the HTTP daemon. The `client` package negotiates identities, exchanges requests, and routes explicitly mapped HTTP origins or TCP destinations to a replacement server. The `desktop` package reserves a local handset number and coordinates shared on-disk stores across native app processes.

The emulator owns guest sockets, callback timing, replay and save states. Native apps use an embedded client transport that calls the handlers directly. See [the Raptor protocol notes](docs/protocol.md) for the guest ordinal map.

KTF Demon Hunter starts each handset with 9,999 virtual KOIN. The seven catalog prices are 1, 2, 3, 5, 10, 20 and 29 KOIN. Wallets and checkout confirmations persist in `<ranking-db>.koin.json`. The game’s separate phone-bill payment option returns its usual virtual acknowledgement.

Jinjja Janggi uses KTF datagrams. The emulator resolves its game hostname locally and passes each request to the embedded or configured Networkd server. Profiles, rooms and queued updates for the other handset share `<ranking-db>.janggi.json`.

## Virtual SMS

The native app assigns a number to each open handset. Set a different `ARAM_NETWORK_NUMBER` per player when connecting to a standalone server. The client posts to `/v1/sms/send`, `/v1/sms/peek`, and `/v1/sms/ack`. A send includes a unique 32-character lowercase hexadecimal ID, the destination number, and 1 to 255 raw body bytes. Peek returns the oldest waiting message for that number. The recipient acknowledges it after storing it in its emulated inbox.

The daemon saves mailboxes next to the ranking database in `<db>.sms.json`. It holds up to 64 pending messages per number and 1,024 in total. Retries with the same ID and contents are idempotent while pending and across the most recent 16,384 acknowledgments. Keep older standalone daemon versions on a separate database path when using the built-in service. Virtual numbers identify routing destinations. Anyone with access to the listener can select a number.

## Development

```sh
go test ./...
go vet ./...
```
