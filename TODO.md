# TODO

## Local instance (next session, on the operator's machine)

The cloud session that built OMNI could not reach APRS-IS or any of the
upstream APIs. These steps need a real network and the operator's machine.

1. Repository housekeeping
   - [ ] Delete the leftover remote branch: `git push origin --delete claude/magical-wright-oyvxz3`
   - [ ] Point the clone at the new name: `git remote set-url origin https://github.com/cstroie/omni.git`
2. Build and offline check
   - [ ] `make` (vet, test, build), then `./omni -console -as YO3JAZ-9`
   - [ ] Run every command in the console; `set home <grid>` first, since the
         console hears no positions
3. Install as a service
   - [ ] Create the user: `useradd -r -s /sbin/nologin omni` (Alpine: `adduser -S -D -H omni`)
   - [ ] `sudo make install`, then `install-systemd` or `install-openrc`
   - [ ] Edit `/etc/omni/omni.conf`: `[aprsis] call` (default OMNI, the bot
         name), `[http] listen = 127.0.0.1:8073`, optional `public_listen`
   - [ ] Create `/etc/omni/keys.conf` (mode 0600, owner omni): `[aprsis] passcode`
         (`omni passcode OMNI`, or of the call set above), `[aprsfi] key`,
         `[hamqth] user`/`password`
   - [ ] Start and check logs (`journalctl -u omni -f` or `/var/log/omni/omni.log`),
         SIGHUP reload, clean stop
4. Live APRS-IS test (from APRSdroid or aprs.fi, sending to OMNI)
   - [ ] Login is `verified`; `#filter` shows `g/OMNI b/...`
   - [ ] `ping`, `?`, `? 2`: ack received, reply arrives, retries stop on ack
   - [ ] Reply-ack (`{MM}AA`) and plain `ackMM` both handled by the client
   - [ ] Long reply is segmented in at most 3 parts; duplicate is not answered twice
   - [ ] Beacon/status appears on aprs.fi under the bot's login call
5. Upstream APIs: run each command once against the real service and fix
   any field names (list below). The private status page (`/`) shows
   errors per upstream host; `-console` with `log.level = debug` helps.
6. Gateways (only if wanted)
   - [ ] `gateway.allow`; SMTP settings and password; `mail` to yourself
   - [ ] Reply path: `smtp.reply = omni+{call}@domain` delivered to the
         Maildir (fetchmail, or MTA pipe to `omni mail-in`); reply arrives on APRS
   - [ ] Telegram bot via @BotFather, token in keys.conf; `/start`, `tg`, reply
   - [ ] DAPNET credentials; `dapnet` to your own pager call
7. Data downloads: after start, check `store.dir` holds `repeaters.json`,
   `tle.txt`, `satnogs.json`; then `rpt`, `satpass iss`, `satfreq iss`
8. Commit fixes to `main`, update this file.

## Before going on air

- [ ] Live test on real APRS-IS (`rotate.aprs2.net:14580`) from APRSdroid or
      aprs.fi: login, `#filter` update, ack, reply, retries, segmentation.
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

- [ ] aviationweather.gov: METAR/TAF JSON (`icaoId`, `rawOb`, `rawTAF`, `lat`, `lon`)
- [ ] NOAA SWPC: Kp products (both array and object layouts are handled)
- [ ] POTA (`api.pota.app`): spots, activations, park lookup
- [ ] SOTA (`api2.sota.org.uk`): spots, alerts, summit lookup; the host may have moved
- [ ] DXSummit: spot fields (`de_call`, `dx_call`, `frequency`, `time`, `info`)
- [ ] HearHam and repeatermap.de: repeater fields
- [ ] Overpass API: `out center` output
- [ ] findu.com `wxnear.cgi` (often down) and aprs.fi `what=wx`
- [ ] SatNOGS DB transmitters and CelesTrak TLE groups
- [ ] SondeHub: `/sondes` and `/predictions` (fields and `data` trajectory)
- [ ] HamQTH, callook.info, RadioID
- [ ] Telegram Bot API, DAPNET (`hampager.de/api/calls`), the chosen SMS provider

## Features not yet built

- [ ] Localisation (`set lang xx`) for fixed bot texts.
- [ ] Inbound SMS (provider webhooks; needs an HTTP endpoint on the private
      listener).
- [ ] `cwop` without findu.com: a nearest-station source that is reliable.
- [ ] Deep-space orbits (SDP4) for high satellites; `satpass` now declines them.
- [ ] Status page: pending store-and-forward messages, groups, gateway quotas.

## Known limitations

- [ ] SIGHUP reload applies only `log.level`; every other config change
      needs a restart, which drops the APRS-IS link. Apply safe changes
      live (rate limits, units, gateway lists, disabled commands, beacon,
      API keys) and say in the log which ones still need a restart.
- [ ] `sms.header` is a comma-separated list, so header values cannot
      contain commas.
- [ ] APRS-IS source calls are unauthenticated: admin and gateway access
      rely on callsign lists only. Consider a verification step for gateway
      users (e.g. a code sent by email to the operator).
