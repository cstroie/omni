# TODO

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

- [ ] `sms.header` is a comma-separated list, so header values cannot
      contain commas.
- [ ] APRS-IS source calls are unauthenticated: admin and gateway access
      rely on callsign lists only. Consider a verification step for gateway
      users (e.g. a code sent by email to the operator).
