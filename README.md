# doorman

Doorman sits in front of a self-hosted web app (Seerr, for example) and shows your announcements before users get in. Each user clicks OK once. They don't see the page again until you post something new.

```
browser ──▶ Traefik ──▶ doorman :8080 ──▶ Seerr
                              │
                              └─ unacknowledged announcements? show them first
```

- Announcements are written in Markdown, with image upload (button, paste or drag-and-drop).
- Labels: **Info**, **Important**, **Urgent**.
- Optional start and end dates, and drafts.
- Editing an announcement can require everyone to acknowledge it again, or not (for typo fixes).
- Optional per-announcement confirmation: visitors must tick "I've read this" on that announcement before they can continue.
- Three themes: Midnight, Slate, Paper. The admin UI uses the same theme as the gate.
- The admin UI runs on a separate port that you keep off the internet.

## Quick start

```yaml
services:
  doorman:
    image: ghcr.io/OWNER/doorman:latest
    container_name: doorman-seerr
    restart: unless-stopped
    environment:
      - PUID=1000
      - PGID=1000
      - TZ=America/New_York
      - UPSTREAM_URL=http://seerr:5055
      - ADMIN_PASSWORD=changeme
    ports:
      - 8080:8080   # gate: point your reverse proxy here instead of Seerr
      - 8081:8081   # admin: LAN only
    volumes:
      - ./config:/config
```

1. Start it with `docker compose up -d`.
2. Open `http://<server>:8081` and log in with `ADMIN_PASSWORD`.
3. Write an announcement.
4. Change your reverse proxy so the public hostname for Seerr points at doorman's port `8080` instead of Seerr's.

If `ADMIN_PASSWORD` is unset, doorman generates a password on first start and prints it once in the logs (`docker logs doorman-seerr`). It keeps working across restarts. Set `ADMIN_PASSWORD` to replace it.

### Traefik

Move the router from Seerr to doorman and point the service at port `8080`:

```yaml
services:
  doorman:
    # ...as above, but without the 8080 port mapping...
    labels:
      - traefik.enable=true
      - traefik.http.routers.requests.rule=Host(`requests.example.com`)
      - traefik.http.routers.requests.entrypoints=websecure
      - traefik.http.routers.requests.tls.certresolver=letsencrypt
      - traefik.http.services.requests.loadbalancer.server.port=8080

  seerr:
    # remove Seerr's own traefik labels, or set traefik.enable=false
```

Any reverse proxy works the same way: send the hostname to doorman's port `8080`.

## Configuration

| Variable | Default | Description |
| --- | --- | --- |
| `UPSTREAM_URL` | required | The app doorman sits in front of, for example `http://seerr:5055`. |
| `PUID` / `PGID` | `1000` | User and group that own the files in `/config`. |
| `TZ` | `Etc/UTC` | Timezone for logs and for the start/end dates you enter in admin. |
| `ADMIN_PASSWORD` | generated | Admin login password. |
| `BYPASS_PATHS` | empty | Comma-separated paths that are never gated, for example `/login,/setup`. Each entry matches the path and everything under it. |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error`. `debug` logs every gated page load. |
| `GATE_PORT` / `ADMIN_PORT` | `8080` / `8081` | Container ports, if you need to change them. |

Everything doorman stores lives in `/config`:
- `doorman.db` (SQLite): announcements, acknowledgements, settings
- `uploads/`: images

Back up that folder.

## What gets gated

Only full page loads in a browser: `GET` requests with `Sec-Fetch-Mode: navigate`, or `Accept: text/html` on older browsers. Everything else goes straight to the app, including:
- API calls
- images, scripts and other assets
- websockets
- mobile apps that use the app's API key

Doorman reserves the path prefix `/__doorman/` for its own files and the OK button.

Behaviour to know about:

- **Acknowledgements are per browser.** A user on a phone and a laptop clicks OK on each. Clearing cookies shows the announcements again. The cookie is `doorman_vid` and lasts 400 days.
- **Open tabs aren't interrupted.** Seerr is a single-page app, so someone who already has it open sees a new announcement on their next full page load or visit.
- **The "Acknowledged" count** in admin is the number of browsers that clicked OK on the current version of the announcement.
- **If the database fails, doorman lets traffic through** rather than locking users out, and logs the error.
- **Requests the browser cancels are logged at `debug`, not as warnings.** Seerr fires many API requests per page and the browser cancels the unfinished ones when the user moves on. Real upstream failures (Seerr down, connection refused, timeouts) are still logged as warnings.

## Admin

- **Announcements:** create, edit, delete (the × at the end of each row, after a confirmation); see status (draft / scheduled / live / expired) and acknowledgement counts.
- **Require confirmation:** a checkbox on each announcement. The gate shows a checkbox on that card, and the button stays disabled until every such box is ticked. The server enforces this too. Turning it on for an announcement people already acknowledged doesn't show it to them again unless you also tick "Require re-acknowledgement".
- **Require re-acknowledgement:** a checkbox when editing. Leave it off for small fixes. Turn it on when the change matters, and everyone sees the announcement again.
- **Preview gate:** shows what a first-time visitor sees right now.
- **Reset all acknowledgements:** everyone sees every live announcement again. Useful while testing.
- **Settings:** heading, subheading, button label, confirmation checkbox label and theme. The theme applies to the gate and to the admin UI.

Images: PNG, JPEG, GIF or WebP, up to 10 MB. Doorman checks the file content, not the extension, and rejects SVG. Images are deleted when no announcement uses them any more.

### Blocking password guessing with fail2ban

Doorman doesn't lock anyone out after wrong passwords. It waits a second before answering, checks one password at a time, and logs every failure:

```
level=WARN msg="failed admin login" remote=192.168.1.50:51234
```

To block an address after repeated failures, point [fail2ban](https://github.com/fail2ban/fail2ban) at that line. Seerr recommends the same approach.

`/etc/fail2ban/filter.d/doorman.conf`:

```ini
[Definition]
failregex = failed admin login.* remote=\[?<HOST>\]?:\d+
ignoreregex =
```

`/etc/fail2ban/jail.d/doorman.local`:

```ini
[doorman]
enabled   = true
filter    = doorman
logpath   = /var/lib/docker/containers/*/*-json.log
banaction = iptables-allports
chain     = DOCKER-USER
maxretry  = 5
findtime  = 10m
bantime   = 1h
```

- **`chain = DOCKER-USER`:** traffic to Docker's published ports never reaches the usual `INPUT` chain, so a ban placed there has no effect.
- **`logpath`:** this assumes Docker's default `json-file` log driver.
- **Check the filter:** run `fail2ban-regex /var/lib/docker/containers/<id>/<id>-json.log /etc/fail2ban/filter.d/doorman.conf` after a failed login. Get `<id>` from `docker inspect -f '{{.Id}}' doorman-seerr`.
- **Direct connections only:** the logged address is whatever connected to the admin port. If the admin port sits behind a reverse proxy, that's the proxy, and banning it locks you out too.

## Development

```sh
go test ./...
./scripts/vulncheck.sh      # known vulnerabilities, using the Go version the image is built with (needs Docker)
UPSTREAM_URL=http://localhost:5055 CONFIG_DIR=./config ADMIN_PASSWORD=dev go run ./cmd/doorman
docker build -t doorman:dev .
```

### End-to-end tests

`e2e/` holds browser tests ([Playwright](https://playwright.dev)) that run the real image in front of a small fake app. They cover:
- **The gate:** gating and pass-through, websockets, cookie stripping, the redirect check.
- **The admin UI:** creating with a pasted image, required confirmation, delete dialogs, themes.
- **The container:** PUID/PGID, the healthcheck, and data surviving a recreate.

They need Docker and Node:

```sh
cd e2e
npm install
npx playwright install chromium
npm test
```

`npm test` builds `doorman:e2e` from this repo first. To test an image you already built, set `DOORMAN_IMAGE`. The stack runs on `127.0.0.1:18480` (gate) and `127.0.0.1:18481` (admin, password `e2e-admin-password`) and is removed afterwards. Set `KEEP_STACK=1` to leave it running.

CI runs the Go tests and these tests on every push and pull request, including Dependabot's weekly update PRs, and only publishes the image when both pass.

See [ROADMAP.md](ROADMAP.md) for planned features.
