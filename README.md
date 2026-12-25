# OMNI — multi-service APRS-IS bot

OMNI is one APRS station that answers many services by message: weather,
callbook, propagation, positions, store-and-forward, email/Telegram/DAPNET
gateways and more. Send `?` to `OMNI` for the command list.

Inspired by [qrmbot](https://github.com/molo1134/qrmbot) (IRC) and by
WXBOT, EMAIL-2, WHO-IS, ANSRVR on APRS.

- Go, single static binary (~11 MB, mostly net/http and TLS), stdlib only, `CGO_ENABLED=0`.
- Runs as a service under systemd or OpenRC; Linux amd64/arm/arm64/mips.
- Modular: one package per command group, compiled in by import,
  disabled at runtime by config.

## Status

Phases 1-9 done.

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
| `today`, `tomorrow [loc]` | one-day forecast | Open-Meteo |
| `metar [ICAO\|loc]`, `taf ...` | airport weather, nearest airport | aviationweather.gov |
| `track [call]` | speed, course, altitude | heard / aprs.fi |
| `riseset [loc]` | sun and moon rise/set, phase | computed |
| `whois <call>` | name, QTH, country, grid, QSL, DMR id | HamQTH, callook.info, RadioID |
| `prop [band\|vhf]`, `solar` | HF conditions, solar indices | hamqsl.com |
| `kp` | planetary K now, 3-day max | NOAA SWPC |
| `pota [band] [mode] [call] [near] [topN]` | POTA spots; `pota alerts`, `pota <park>` | api.pota.app |
| `sota [band] [mode] [call] [topN]` | SOTA spots; `sota alerts`, `sota <summit>` | api2.sota.org.uk |
| `dx [band] [mode] [call] [topN]` | DX cluster spots | DXSummit |
| `quake [loc\|big] [topN]` | recent quakes near you, or M6+ worldwide | USGS |
| `qcode <QXX>` | Q-code meaning | built in |
| `rpt [band] [mode] [topN] [loc]` | nearest repeaters (FM/DMR/C4FM/D-STAR) | HearHam, repeatermap.de (daily) |
| `near <category> [topN] [loc]` | nearest fuel, hospital, pharmacy, atm, hotel, peak... | OpenStreetMap Overpass |
| `cwop [station\|loc]` | weather station report, nearest by default | findu.com, aprs.fi |
| `seen <call>` | when and where a station was last heard | heard / aprs.fi |
| `msg <call> <text>` | store and forward: delivered when heard (7 days), sender notified; `inbox` | built in |
| `join`/`leave <group>`, `groups [group]` | groups (2-9 letters/digits) | built in |
| `cq <group> <text>` | message all members of a group | built in |
| `bln [0-9] <text>` | APRS bulletin, repeated 3x every 20 min (admins) | built in |
| `alias [name [addr]]` | personal address book: email, `tg:@user`, `sms:+num`, `dapnet:call` | gateways |
| `mail <alias\|addr> <text>` | email; replies come back to the station | SMTP out, Maildir in |
| `posmsg <alias\|addr> [text]` | email your position with map links | SMTP |
| `tg <alias\|@user> <text>` | Telegram message; replies come back | Telegram Bot API |
| `dapnet`/`dapnethp <call> <text>` | page a DAPNET pager (high priority) | hampager.de |
| `sms <alias> <text>` | SMS through a configurable HTTP provider | any HTTP API |
| `set [units ..] [home <loc>]` | your default units and fallback location | built in |
| `m8b <question>` | magic 8-ball | built in |
| `[exec.NAME]` in config | any external program as a command | local |
| `satpass <sat> [topN] [loc]` | next passes over 10 deg: day, AOS, duration, max elevation, direction | CelesTrak TLE, SGP4 (built in) |
| `vispass <sat> [topN] [loc]` | visible passes, 7 days (satellite sunlit, sky dark) | same |
| `satfreq <sat> [page]` | active amateur uplink/downlink frequencies and modes, one per message | SatNOGS DB |
| `sonde [serial] [loc]` | nearest radiosonde or by serial (landing forecast if `sonde.predictions`) | SondeHub |

Aliases: `whereis`, `whereami`, `bearing`, `moonphase`, `sunrise`, `sunset`.
Append `imperial`/`imp` or `metric` to any command to choose units
(default `bot.units`). After 3 unknown commands in 10 minutes a station
is ignored for a while. Messages without an id are de-duplicated by text.

`loc` is a callsign, grid (`KN25tp`), `lat,lon`, or place name with
optional country code (`paris fr`). Empty means your own position.

Shortcuts: a bare location is a weather request (`KN25`, `paris fr`,
`45.6,25.6`), a bare ICAO code is a METAR (`LRBV`), and a bare date word
is a forecast for your position (`friday`). Date words work with `wx`,
`sun`, `riseset`, `moon`: `today`, `tomorrow`, `tonight`, `mon`..`sun`,
`1d`..`7d`. `metar full` adds the TAF; `topN` returns several results.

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
systemctl reload omni           # SIGHUP: apply config changes live (see INSTALL.md)
```

OpenRC:
```
make install-openrc && rc-update add omni default && rc-service omni start
tail -f /var/log/omni/omni.log
rc-service omni reload
```

Edit `/etc/omni/omni.conf` first: `bot.owner` (your callsign) is required.

## Gateways

APRS-IS source callsigns are not authenticated: anyone can send as any
call. So the gateways serve only calls in `gateway.allow` (plus the owner
and `bot.admins`), with a daily quota (`gateway.daily`, 20). Each outgoing
message says it came from a station via APRS, unverified. Replies reach a
station only from an address or chat it wrote to in the last 7 days.

- **Email out:** any SMTP server (`[smtp]`). Use STARTTLS or TLS, and
  put the password in keys.conf.
- **Email in:** set `smtp.reply = omni+{call}@your.domain` so replies
  carry the callsign. Deliver that address to the Maildir in
  `mail.maildir`. You can use fetchmail/getmail, or an MTA alias that
  pipes to `omni mail-in /var/lib/omni/Maildir`.
- **Telegram:** create a bot with @BotFather and put `telegram.token` in
  keys.conf. Recipients send `/start` to the bot once; stations then
  reach them as `tg @username`. A reply in the chat goes back to the
  station.
- **DAPNET:** `dapnet.user` and `dapnet.password` in keys.conf.
- **SMS:** `[sms]` url, method, body template and header. The `{to}`,
  `{text}` and `{from}` placeholders are escaped for URL, form or JSON.
  Numbers must be in the sender's address book unless
  `sms.allow_numbers`.

## Web pages

Optional, off by default (`[http]` in the config):

| Listener | Paths |
|---|---|
| `public_listen` | `/commands` (user guide, generated from the commands), `/commands.json`, `/healthz` |
| `listen` (private) | all of the above plus `/` status page, `/status.json`, `/metrics` (Prometheus) |

The status page shows the APRS-IS link, filter, traffic counters, per-command
and per-upstream-service calls, errors and latency, and the last 50 requests
(arguments hidden unless `http.show_args`). Put a reverse proxy in front of
`public_listen` for TLS.

## Writing a command

```go
package mycmd

import "github.com/cstroie/omni/internal/bot"

func init() { bot.Register(hello{}) }

type hello struct{}

func (hello) Names() []string { return []string{"hello", "hi"} }
func (hello) Help() string    { return "hello: say hello" }
func (hello) Run(c *bot.Ctx) ([]string, error) {
	return []string{"Hello " + c.From}, nil
}
```

Add `_ "github.com/cstroie/omni/plugins/mycmd"` to `cmd/omni/plugins.go`.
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

Ideas merged from qrmbot, MPAD (DF1JSL) and the 9M2PJU-4 bot.

1. ~~Core~~
2. ~~Positions and location commands~~
3. ~~Radio info~~ (`cwop` moved to 5: needs a nearby-station source)
4. ~~Query language~~
5. ~~Nearby~~
6. ~~Community~~
7. ~~Gateways~~ (inbound SMS needs provider webhooks: later)
8. ~~Space~~ (SGP4 checked against python-sgp4, passes against PyEphem)
9. ~~Extras~~: `m8b`, `set` preferences, `make dist`, CI. Open: localisation,
   registered tocall (PR to hessu/aprs-deviceid), inbound SMS webhooks.

## Notes

- Uses experimental tocall `APZOMN` until one is registered.
- Bot transmits only to APRS-IS; IGates deliver replies to RF stations.
- Gateways will be limited to registered users. No encryption on air.

Installation: [INSTALL.md](INSTALL.md). Open items: [TODO.md](TODO.md).

License: MIT, see [LICENSE](LICENSE).
