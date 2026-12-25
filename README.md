# OMNI — multi-service APRS-IS bot

OMNI is one APRS station that answers many services by message: weather,
callbook, propagation, positions, store-and-forward, email/Telegram/DAPNET
gateways and more. Send `?` to `OMNI` for the command list.

Inspired by [qrmbot](https://github.com/molo1134/qrmbot) (IRC) and by
WXBOT, EMAIL-2, WHO-IS, ANSRVR on APRS.

- Go, single static binary (~3.5 MB), stdlib only, `CGO_ENABLED=0`.
- Runs as a service under systemd or OpenRC; Linux amd64/arm/arm64/mips.
- Modular: one package per command group, compiled in by import,
  disabled at runtime by config.

## Status

Phases 1-2 done.

- Core: APRS-IS client with reconnect, packet codec (messages, acks,
  reply-acks, third-party; positions uncompressed, compressed, Mic-E;
  objects, items), ack/retry/dedupe, reply segmentation, rate limiting,
  dispatcher, persistent store, console mode, beacon.
- Positions: every station that uses the bot joins a `b/` filter, so its
  later positions are heard and cached; aprs.fi API as fallback.

| Command | Purpose | Source |
|---|---|---|
| `?`, `help [cmd]` | command list / help | |
| `ping`, `ver`, `utc` | liveness, version, time | |
| `where [call]` | last position, distance from you | heard / aprs.fi |
| `dist <loc> [from <loc>]` | distance and bearing | |
| `grid [loc]` | Maidenhead locator | |
| `sun [loc]`, `moon` | sunrise/set, moon phase | computed |
| `wx [loc]`, `wxf [loc]` | weather now, 3-day forecast | Open-Meteo |
| `metar [ICAO\|loc]`, `taf ...` | airport weather, nearest airport | aviationweather.gov |

`loc` is a callsign, grid (`KN25tp`), `lat,lon`, or place name with
optional country code (`paris fr`). Empty means your own position.

## Build

```
make            # vet, test, build ./omni
make cross      # dist/omni-linux-{amd64,arm64,armv6,armv7,mipsle}
```

## Try it offline

```
./omni -console -as YO6XXX-9
YO6XXX-9> ?
  -> YO6XXX-9: Cmds: ping utc ver. Send ? <cmd> for help.
```

## Install

```
make install                    # /usr/local/bin/omni, /etc/omni/omni.conf
useradd -r -s /sbin/nologin omni          # Alpine: adduser -S -D -H omni
./omni passcode OMNI            # put in /etc/omni/keys.conf, mode 0600:
                                #   [aprsis]
                                #   passcode = NNNNN
```

systemd:
```
make install-systemd && systemctl daemon-reload && systemctl enable --now omni
journalctl -u omni -f
systemctl reload omni           # SIGHUP: reload log level
```

OpenRC:
```
make install-openrc && rc-update add omni default && rc-service omni start
tail -f /var/log/omni/omni.log
rc-service omni reload
```

Edit `/etc/omni/omni.conf` first: `bot.owner` (your callsign) is required.

## Writing a command

```go
package mycmd

import "github.com/cstroie/aprs/internal/bot"

func init() { bot.Register(hello{}) }

type hello struct{}

func (hello) Names() []string { return []string{"hello", "hi"} }
func (hello) Help() string    { return "hello: say hello" }
func (hello) Run(c *bot.Ctx) ([]string, error) {
	return []string{"Hello " + c.From}, nil
}
```

Add `_ "github.com/cstroie/aprs/plugins/mycmd"` to `cmd/omni/plugins.go`.
Each returned line is split into ≤67-char messages (max `bot.max_parts`).

## Layout

```
cmd/omni/          main, daemon wiring, plugin imports
internal/aprs      packet decode/encode, passcode
internal/aprsis    APRS-IS client
internal/msg       segmentation, ack/retry/dedupe engine
internal/bot       registry, dispatcher, rate limiter
internal/store     JSON-lines key/value store
internal/config    INI parser
plugins/           commands
init/              systemd unit, OpenRC script + conf.d
```

## Roadmap

1. ~~Core~~
2. ~~Positions and location commands~~
3. Radio info: `whois`, `solar`/`bands`/`kp`, `pota`/`sota`, `dx`, `quake`.
4. Community: `seen`, store-and-forward `msg`, groups `cq`/`join`, bulletins.
5. Email gateway: SMTP out, Maildir / `omni mail-in` inbound, registration.
6. Telegram, DAPNET, SMS gateways; `exec` adapter for external scripts.
7. Satellite passes, repeaters, registered tocall.

## Notes

- Uses experimental tocall `APZOMN` until one is registered.
- Bot transmits only to APRS-IS; IGates deliver replies to RF stations.
- Gateways will be limited to registered users. No encryption on air.

License: not yet chosen.
