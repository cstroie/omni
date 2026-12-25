# TODO

## Local instance (on the operator's machine)

The cloud session that built OMNI could not reach APRS-IS or any of the
upstream APIs. These steps need a real network and the operator's machine.

Status 2026-12-25: OMNI runs live on APRS-IS as `OMNI` from a local,
gitignored config (`local/omni.conf`, `local/keys.conf`, state in
`local/state/`), started by hand with `./omni -c local/omni.conf`, not
yet as a service. Beacon: Tirgoviste, KN24rw.

1. Repository housekeeping
   - [x] Delete the leftover remote branch (done; `main` is the default)
   - [x] Point the clone at the new name (`git@github.com:cstroie/omni.git`)
2. Build and offline check
   - [x] `make` (vet, test, build), then `./omni -console -as YO3JAZ-9`
   - [x] Run every command in the console; `set home <grid>` first, since the
         console hears no positions. The console now starts the data
         services (repeaters, satellites), so `rpt`/`satpass`/`satfreq` work.
3. Install as a service
   - [ ] Create the user: `useradd -r -s /sbin/nologin omni` (Alpine: `adduser -S -D -H omni`)
   - [ ] `sudo make install`, then `install-systemd` or `install-openrc`
   - [ ] Edit `/etc/omni/omni.conf`: `[aprsis] call` (default OMNI, the bot
         name), `[http] listen = 127.0.0.1:8073`, optional `public_listen`
   - [ ] Create `/etc/omni/keys.conf` (mode 0600, owner omni): `[aprsis] passcode`
         (`omni passcode OMNI`, or of the call set above), `[aprsfi] key`,
         `[hamqth] key` (API key)
   - [ ] Start and check logs (`journalctl -u omni -f` or `/var/log/omni/omni.log`),
         SIGHUP reload, clean stop
4. Live APRS-IS test (from APRSdroid or aprs.fi, sending to OMNI)
   - [x] Login is `verified`; `#filter` shows `g/OMNI b/...` (`g/OMNI b/YO3JAZ-7`)
   - [x] `ping`, `?`: ack received, reply arrives, client acks every part
   - [ ] `? 2`; a lost ack, to see the bot retry and stop on the late ack
   - [x] Plain `ackMM` handled (APRSdroid)
   - [ ] Reply-ack (`{MM}AA`): no client tested uses it yet
   - [x] Long reply is segmented in at most 3 parts (`taf`: 4), on whole items
   - [ ] Duplicate (same id sent twice) is not answered twice
   - [x] Beacon/status appears on aprs.fi under the bot's login call
5. Upstream APIs: run each command once against the real service and fix
   any field names (list below). The private status page (`/`) shows
   errors per upstream host; `-console` with `log.level = debug` helps.
6. Gateways (only if wanted)
   - [ ] `gateway.allow`; SMTP settings and password; `mail` to yourself
   - [ ] Reply path: `smtp.reply = omni+{call}@domain` delivered to the
         Maildir (fetchmail, or MTA pipe to `omni mail-in`); reply arrives on APRS
   - [ ] Telegram bot via @BotFather, token in keys.conf; `/start`, `tg`, reply
   - [ ] DAPNET credentials; `dapnet` to your own pager call
7. [x] Data downloads: `store.dir` holds `repeaters.json` (21032),
   `tle.txt` (176), `satnogs.json` (2742); `rpt`, `satpass iss`,
   `satfreq iss` answer
8. [x] Commit fixes to `main`, update this file.

## Before going on air

- [x] Live test on real APRS-IS (`rotate.aprs2.net:14580`) from APRSdroid:
      login, `#filter` update, ack, reply, segmentation. Retries not seen
      yet (every part was acked first time).
- [ ] Confirm the reply-ack format (`{MM}AA`, and plain `ackMM`) with real
      clients.
- [ ] Register a tocall: open a pull request to hessu/aprs-deviceid.
      Until then OMNI uses the experimental `APZOMN`.
- [ ] Test the service under systemd (`systemctl`) and OpenRC (Alpine,
      `rc-service omni start|reload|stop`).

## Upstream APIs to verify live

The field names below were written from memory and tested only against
mocked responses. Check each against the real service; the status page's
upstream table shows failures.

- [x] aviationweather.gov: METAR/TAF JSON (`icaoId`, `rawOb`, `rawTAF`, `lat`, `lon`)
- [x] NOAA SWPC: Kp products
- [x] hamqsl.com (`prop`, `solar`), Open-Meteo (`wx`), USGS (`quake`)
- [x] POTA (`api.pota.app`): spots, activations, park lookup
- [ ] SOTA: alerts and summit lookup work; `/spots/N/all` now returns a
      `DEPRECATED` placeholder. SOTA's API terms (api-db2.sota.org.uk/docs)
      bar AI-written clients without prior approval and ask developers to
      join their API-consumers group, so the new endpoint was not looked
      up. Disabled on the local instance (`bot.disable = sota`). Operator
      to ask SOTA for approval, or remove the command.
- [x] DXSummit: spot fields
- [x] HearHam: repeater fields (some upstream records are garbled,
      e.g. "Judeoul" for "Judetul"); repeatermap.de not checked separately
- [x] Overpass API: `out center` output (`near fuel`, `near pharmacy`; the
      502s and timeouts earlier were an Overpass outage)
- [x] findu.com `wxnear.cgi`: rows link to `wxpage.cgi?call=` (the parser
      looked for `wx.cgi`, so `cwop` found no station). findu answers
      curl's default user agent with an empty page, which looked like an
      outage; the bot's user agent gets the full list.
- [x] SatNOGS DB transmitters and CelesTrak TLE groups
- [x] SondeHub `/sondes`: fields confirmed; `sonde <serial>` now uses the
      3-hour worldwide list (`/sondes?last=10800`), not the predictor
- [ ] SondeHub `/predictions`: refused with HTTP 403 ("access is currently
      limited", https://github.com/projecthorus/sondehub-infra/wiki/3rd-party-predictor-access).
      Now opt-in (`sonde.predictions`, default off) and a failure no longer
      breaks the reply. Ask SondeHub for access if the landing forecast is wanted.
- [x] HamQTH (API v2 with an API key; the user/password login is removed),
      callook.info (tried first for US calls), RadioID
- [ ] Telegram Bot API, DAPNET (`hampager.de/api/calls`), the chosen SMS provider

## Features not yet built

- [ ] Localisation (`set lang xx`) for fixed bot texts.
- [ ] Inbound SMS (provider webhooks; needs an HTTP endpoint on the private
      listener).
- [ ] Deep-space orbits (SDP4) for high satellites; `satpass` now declines them.
- [x] Status page: pending store-and-forward messages (no text), groups
      and members, gateway use today; plugins add sections with
      `bot.RegisterStatus`.

## Known limitations

- [x] SIGHUP applies config changes live (limits, admins, disabled and
      `[exec.*]` commands, API keys, gateways, beacon); keys read only at
      startup keep their old value and the log names them (INSTALL.md).
      Tried live 2026-12-25: SIGHUP applied `bot.admins`, reported
      `http.listen` as needing a restart, APRS-IS link stayed up.
- [x] A METAR longer than one message is cut before the temperature
      group (`... BKN200` / `02/M03 Q1018`), not at a random word.
- [x] `satfreq` pages: one transmitter per message, the last one says how
      to get the next page (`(+11: sf iss 2)`); same-frequency entries
      are merged (`dn 437.8 FSK/SSTV`).
- [x] `sms.header`: one whole header per key (`header`, `header2` ...
      `header9`), so values may contain commas.
- [ ] APRS-IS source calls are unauthenticated: admin and gateway access
      rely on callsign lists only. Consider a verification step for gateway
      users (e.g. a code sent by email to the operator).
