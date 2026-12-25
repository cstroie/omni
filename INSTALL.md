# Installing OMNI

OMNI is one static binary with no runtime dependencies. It runs on any
Linux (amd64, arm64, armv6/v7, mipsle) under systemd or OpenRC.

## 1. Get the binary

**From source** (Go 1.22 or newer):

```sh
git clone https://github.com/cstroie/omni.git
cd omni
make            # vet, test, build ./omni
```

**Cross-compile** for another machine (e.g. a Raspberry Pi):

```sh
make dist       # dist/omni-linux-<arch>-<version>.tar.gz + SHA256SUMS
```

Each tarball holds the binary, `init/`, `omni.conf.example`, `README.md`
and `LICENSE`. Copy it to the target, unpack it and continue there from step 2
(use `install -m755 omni /usr/local/bin/omni` instead of `make install`).

**Try it first**, without any network or config:

```sh
./omni -console -as N0CALL-9
```

Type commands as a station would (`?`, `ping`, `set home KN25tp`, `wx`).
Replies are printed instead of sent. Ctrl-D quits.

## 2. Service user and files

```sh
sudo useradd -r -s /sbin/nologin omni      # Alpine: sudo adduser -S -D -H omni
sudo make install                          # /usr/local/bin/omni, /etc/omni/omni.conf
```

`make install` never overwrites an existing `/etc/omni/omni.conf`.

| Path | Purpose |
|---|---|
| `/usr/local/bin/omni` | binary |
| `/etc/omni/omni.conf` | configuration (0640) |
| `/etc/omni/keys.conf` | secrets, overrides omni.conf (0600, owner omni) |
| `/var/lib/omni/` | state: positions, messages, groups, prefs, downloaded data |

## 3. Configure

Edit `/etc/omni/omni.conf`. The minimum:

```ini
[bot]
# The alias stations send messages to.
name = OMNI
# Your callsign: station identification and admin.
owner = YO3JAZ

[aprsis]
# Login callsign, defaults to bot.name.
#call = OMNI
servers = rotate.aprs2.net:14580, euro.aprs2.net:14580

[beacon]
lat = 45.6520
lon = 25.5942

[store]
dir = /var/lib/omni
```

Put secrets in `/etc/omni/keys.conf`, same syntax:

```sh
omni passcode OMNI   # prints the APRS-IS passcode of the login call
sudo install -m600 -o omni -g omni /dev/null /etc/omni/keys.conf
sudoedit /etc/omni/keys.conf
```

```ini
[aprsis]
passcode = 12345

# Optional, https://aprs.fi/account/
[aprsfi]
key = 12345.abcdefgh

# Optional, for worldwide whois: a HamQTH API key (HamQTH settings,
# Account & privacy, Apps and API keys).
[hamqth]
key = hqk_0123...
```

Comments go on their own line (`#` or `;`); text after a value is part of
the value.

Every option is documented in `omni.conf.example`. Optional parts:

- **Status pages:** `[http] listen = 127.0.0.1:8073` shows status, metrics
  and the command guide. Keep it private. `public_listen = 0.0.0.0:8080`
  serves only the command guide and `/healthz`.
- **Gateways:** email, Telegram, DAPNET, SMS. They are only for calls in
  `gateway.allow`; see the README "Gateways" section.
- **External commands:** add `[exec.NAME]` sections.

## 4. Run as a service

### systemd

```sh
sudo make install-systemd
sudo systemctl daemon-reload
sudo systemctl enable --now omni
journalctl -u omni -f
```

The unit runs as `omni` with a hardened sandbox, and systemd creates
`/var/lib/omni`.

### OpenRC (Alpine, Gentoo)

```sh
sudo make install-openrc
sudo rc-update add omni default
sudo rc-service omni start
tail -f /var/log/omni/omni.log
```

Options (config path, user, log file, extra flags) are in `/etc/conf.d/omni`.

### Reload and stop

SIGHUP rereads `omni.conf` and `keys.conf` and applies them without
dropping the APRS-IS link: log level, rate limits, `max_parts`, admins,
disabled commands, `[exec.*]` commands, API keys, gateway settings,
beacon text and interval, and the settings commands read on each call.

These are read only at startup and need a restart: `bot.name`,
`bot.owner`, `bot.keys`, `aprsis.call`, `servers`, `passcode`, `filter`,
`track_keep`, `track_max`, `store.dir`, `http.listen`,
`http.public_listen`, `mail.maildir`, `mail.poll`, the first
`telegram.token`, and enabling or disabling a background service. A
reload keeps their old values and logs which of them changed (key
names only, never values). A file that does not parse is ignored.

```sh
sudo systemctl reload omni      # or: sudo rc-service omni reload
sudo systemctl restart omni     # or: sudo rc-service omni restart
```

On stop (SIGTERM) it closes the store and exits.

## 5. Check it works

1. The log shows `logresp ... verified`. Without "verified", the passcode
   does not match the login call, and OMNI cannot transmit.
2. From APRSdroid, Xastir or aprs.fi, send `ping` to `OMNI`. You get an
   ack and a `pong`.
3. The bot's beacon appears on aprs.fi under its login call.
4. If `[http] listen` is set, open `http://127.0.0.1:8073/`. Its upstream
   table shows any external service that fails.

## Email replies (optional)

To get replies to `mail`:

1. Set `smtp.reply = omni+{call}@your.domain`.
2. Have mail for that address delivered to `mail.maildir`, for example
   `/var/lib/omni/Maildir`. Either use fetchmail or getmail, or pipe it from
   your MTA:

   ```
   # /etc/aliases (Postfix, with recipient_delimiter = +)
   omni: "|/usr/local/bin/omni mail-in /var/lib/omni/Maildir"
   ```

   The MTA's delivery user must be able to write that directory.

## Uninstall

```sh
sudo systemctl disable --now omni && sudo rm /etc/systemd/system/omni.service
# or: sudo rc-update del omni && sudo rm /etc/init.d/omni /etc/conf.d/omni
sudo rm /usr/local/bin/omni
```

The configuration (`/etc/omni`) and state (`/var/lib/omni`) are left in
place. Remove them yourself if you no longer need them.
