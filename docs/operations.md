# Operations

This is the short version of how to run Helios without breaking it. The only
irreplaceable part of the system is the SQLite file: everything else can be
rebuilt from the repository.

## What a deployment looks like

```
/opt/helios/
├── server/helios-go        binary
├── server/.env             environment, survives updates
├── data/helios.db          the database
├── data/                   scratch space for exports and update requests
└── .release-id             installed release id
```

The service runs as a dedicated non-root user, usually `helios`, with the
database outside the code directory so a deploy never touches it.

```ini
[Unit]
Description=Helios solar monitor
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=helios
Group=helios
WorkingDirectory=/opt/helios/server
EnvironmentFile=/opt/helios/server/.env
ExecStart=/opt/helios/server/helios-go
Restart=on-failure
RestartSec=5
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
ReadWritePaths=/opt/helios/data

[Install]
WantedBy=multi-user.target
```

Save it as `/etc/systemd/system/helios.service`, or keep whatever name your
installation already uses. The author's own container calls it
`helios-go.service`.

### Time zone

At startup Helios reads `time_zone` from Home Assistant (`/api/config`) and
uses it for day boundaries, backfill windows and series labels, so the data
matches the recorder even when the host or container runs in UTC. Set `TZ` in
the envfile (for example `TZ=Europe/Madrid`) to override it, or on a hub with
no Home Assistant.

## Build

The Makefile lives at the repository root, not inside `server-go/`:

```bash
make build
```

That regenerates the templ components, rebuilds the Tailwind CSS and compiles
the binary. It needs the `templ` CLI in `PATH` or at `~/go/bin/templ` (the
Makefile looks there). There is no Node step.

For a cross-compiled release binary:

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
  go build -C server-go -trimpath -ldflags "-s -w" -o /tmp/helios-go ./cmd/server
```

## Deploy a new binary

Do these steps in this order.

```bash
scp /tmp/helios-go root@host:/opt/helios/server/helios-go.new
ssh root@host '
  cp -p /opt/helios/server/helios-go /opt/helios/server/helios-go.bak-$(date +%Y%m%d-%H%M)
  chmod 755 /opt/helios/server/helios-go.new
  mv -f /opt/helios/server/helios-go.new /opt/helios/server/helios-go
  echo 1.2.6 > /opt/helios/.release-id
  systemctl restart helios.service
'
```

Two details matter here:

- **`chmod 755` before the `mv`.** A file copied over SCP arrives as `644`, the
  service user cannot execute it, and systemd fails with `203/EXEC` in a loop.
- **Update `.release-id`.** `/api/version` reports it as `build`. If you forget
  it, the app will claim to run the previous release even though the binary is
  new.

Do not skip the `mv`. Copying a backup, changing permissions and
restarting without the `mv` leaves the old binary in place and looks like a
successful deploy.

## Automatic updates

The app can update itself from the GitHub releases. The mechanism is a systemd
path unit that watches for a request file, not a timer:

```bash
systemctl enable --now helios-update.path
```

When an admin asks for an update from the UI, the app writes
`/opt/helios/data/.update-requested` and the path unit runs the update script.
The release marker is what tells the UI which version is installed.

A hub uses the same script with its own units, `helios-hub-update.path`,
`helios-hub-update.service` and `helios-hub-update.timer`, which point at
`/opt/helios-hub`. Enable them the same way.

To roll back, stop the service, restore the previous binary from the backup
alongside it, set `.release-id` back to that version and start the service. The
database is never downgraded, so a rollback across a schema change is not safe:
check the release notes before doing it.

## Hub mode

One instance can aggregate the summaries of several independent installations.
It is a normal deployment whose envfile sets the mode and its own release
marker:

```
HELIOS_MODE=hub
RELEASE_MARKER=/opt/helios-hub/.release-id
```

- The landing page is `/hub`, the global summary. Installation pages of the
  hub itself (`/inverters`, `/battery`, `/history`, `/charger`, `/car`) redirect
  back to it. Settings keep the profile, users, tokens, updater and the link to
  the installations list, and lose the installation sections.
- It names itself **Helios Hub** in the browser title, the sign-in page, the
  sidebar and the PWA manifest, with the same icons and scope, so installing it
  as an app does not claim to be the installation app. The version stays
  shared: the updater compares against `releases/latest` of the repository and
  two version lines would break both the comparison and `/opt/helios-hub/.release-id`.
- `RELEASE_MARKER` is not optional here. It defaults to
  `/opt/helios/.release-id`, so a hub that shares the host with an installation
  reads the marker of the other deployment: `/api/version` reports its `build`
  and the updater compares a version that is not the one running. A manual
  deploy of the hub writes `/opt/helios-hub/.release-id` and restarts the
  service, the same way the installation does.
- Each installation is registered from `/hub/sites` with its URL and an API
  token created in that installation (Settings > Tokens). The token is stored
  encrypted with the instance key. The name given there is the one the hub
  shows, and renaming the installation from its settings in the hub updates
  both sides.
- Every installation has its own pages under `/hub/{site}/`: today,
  `inverters`, `battery`, `history`, `charger` and, for hub admins,
  `settings`. They are read live from the installation API through the token;
  the hub stores none of it.
- **Token scope.** Read scope is enough for the summary and every page.
  Anything that changes something on the installation (charger on/off, amps,
  schedule, charger photo, settings) is a `POST`/`PUT` and needs a token with
  `read,write` scope whose user is an admin there. With a read-only token the
  hub keeps showing the data and answers the action with a notice saying the
  token lacks permission; with an installation older than 1.13 the settings
  page says the installation has to be updated first. The Home Assistant URL
  and token and the updates of the installation are never exposed to the hub.
- The hub asks every installation for `GET /api/site/summary` every 60 seconds,
  with a 1.5 s timeout and a 30 s in-memory cache. Nothing is stored: a restart
  starts with an empty board.

### Installations that cannot be reached (push mode)

A site behind CGNAT, or one you do not want to publish, reports the other way
round: it posts its summary to the hub. Only outbound connections are used and
the installation opens no extra port.

On the hub, in `/hub/sites`:

1. Add the installation with **how it reports** set to *it posts to the hub*.
   The URL is optional there, and is only used as the card link.
2. Press **issue credential**. The token is shown once, with the two lines to
   copy. Only its fingerprint is stored, so it cannot be read again: reissuing
   it mints a new one and stops the previous from working.

On the installation, add those lines to its envfile and restart the service:

```
HUB_URL=https://helios-hub.example.org
HUB_PUSH_TOKEN=hpush_<prefix>_<secret>
```

The first summary is sent at startup and then every `HUB_PUSH_INTERVAL_SECONDS`
(60 by default, floor of 15). On the board the card is `ok` while the last
message is under 3 minutes old, `stale` up to the 10 minute window, and
`offline` after that: a site that stopped sending never keeps showing its last
figures as current. **Test** on a push site reports when the last message
arrived instead of calling anything.

What arrives is the same contract as the pull path, so both kinds of site are
painted identically. Nothing is written to disk: a hub restart starts with an
empty board and refills with the next round of pushes.

## Backups

The database is the only data that cannot be rebuilt.

- **Litestream** replicates it continuously (every few seconds) to an SFTP
  target, with point-in-time recovery. Point `litestream.yml` at the same file
  and keep the replica on a different machine.
- **A manual copy** before any migration or manual schema work:

```bash
ssh root@host 'python3 - <<EOF
import sqlite3
src = sqlite3.connect("/opt/helios/data/helios.db")
dst = sqlite3.connect("/opt/helios/backups/helios.db.bak-$(date +%Y%m%d-%H%M)")
src.backup(dst)
dst.close(); src.close()
EOF'
```

Use the SQLite backup API as above rather than `cp` on a live database: with WAL
enabled a plain copy can miss the last transactions. Restoring is the reverse:
stop the service, move the backup into place, start it.

## Lost admin password

```bash
curl -X POST http://127.0.0.1:PORT/api/auth/recover
```

It has to run **on the host itself**; requests through a proxy are rejected on
purpose. It returns a temporary password and resets the admin one to that value,
so change it in Settings afterwards.

## Diagnosing

- `systemctl status helios.service` and `journalctl -u helios.service -n 100`.
- `GET /api/version` returns the release id and the version compiled into the
  binary.
- The Home Assistant connection logs one line at startup (`[ha] conectado a
  ...`). If it does not appear, the token or the URL is wrong.
- Live charts are server-rendered fragments, one endpoint per chart:
  `/ui/day-chart`, `/ui/chg-curve`, `/ui/bat-charts`, `/ui/inv-charts`. If a
  chart stops moving but the page works, request the endpoint directly with a
  session cookie.
- A `superfluous response.WriteHeader` message in the log was a bug in the
  streaming wrapper, fixed in 1.2.5. Seeing it means the binary is older than
  that.

## What not to do

- Do not point the service at the database file with a relative path. `DATA_DIR`
  or `HELIOS_DATA_DIR` must be absolute.
- Do not run it as root. It does not need privileges and the unit is written
  for a normal user.
- Do not edit the database by hand while the service is running.
- Do not deploy a binary built for another architecture. The release assets are
  amd64 and arm64.
