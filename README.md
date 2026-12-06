# doorman

Doorman sits in front of a self-hosted web app and shows your announcements before users get in. Each user clicks an acknowledge button to proceed. They don't see the page again until you post a new announcement.

```
browser ──▶ Traefik ──▶ doorman :8080 ──▶ upstream service
                              │
                              └─ unacknowledged announcements? show them first
```

- Announcements are written in Markdown, with image upload (button, paste or drag-and-drop).
  - Images: PNG, JPEG, GIF or WebP, up to 10 MB. Images are deleted when no announcement uses them any more.
- Labels: **Info**, **Important**, **Urgent**.
- Optional start and end dates, and drafts.
- Editing an announcement can require everyone to acknowledge it again, or not.
- Optional per-announcement confirmation: visitors must tick "I've read this" on that announcement before they can acknowledge.
- Preview to see what first-time visitors see.
- Three themes: Midnight, Slate, Paper.
- The admin UI runs on a separate port from the announcement gate.

## Quick start

```yaml
services:
  doorman:
    image: ghcr.io/drslifer/doorman:latest
    container_name: doorman
    restart: unless-stopped
    environment:
      - PUID=1000
      - PGID=1000
      - TZ=America/New_York
      - UPSTREAM_URL=http://example:1234
      - ADMIN_PASSWORD=changeme
    ports:
      - 8080:8080   # gate: point your reverse proxy here instead of your upstream container
      - 8081:8081   # admin: LAN only
    volumes:
      - ./config:/config
```

1. Start it with `docker compose up -d`.
2. Open `http://<server>:8081` and log in with `ADMIN_PASSWORD`.
3. Write an announcement and publish it.
4. Visit your upstream service. Your doorman announcements and an acknowledge button will show.


If `ADMIN_PASSWORD` is unset, doorman generates a password on first start and prints it once in its docker logs. 

### Traefik Example

Move the router from your upstream service to doorman and point the service at port `8080`:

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

  upstream_service:
    # remove upstream_service's own traefik labels, or set traefik.enable=false
```

## Configuration

| Variable | Required? | Default | Description |
| --- | --- | --- | --- |
| `UPSTREAM_URL` | yes |  none | The app doorman sits in front of |
| `PUID` / `PGID` | no | `1000` | User and group that own the files in `/config` |
| `TZ` | no | `Etc/UTC` | Timezone for logs and announcement start/end dates |
| `ADMIN_PASSWORD` | no | generated | Admin login password |
| `BYPASS_PATHS` | no | none | Comma-separated paths that are never gated, for example `/login,/setup`. Each entry matches the path and everything under it |
| `LOG_LEVEL` | no | `info` | `debug`, `info`, `warn` or `error` |
| `GATE_PORT` / `ADMIN_PORT` | no | `8080` / `8081` | Container ports |

Everything doorman stores lives in `/config`:
- `doorman.db` (SQLite): announcements, acknowledgements, settings
- `uploads/`: Admin-uploaded images

## What gets gated

Only full page loads in a browser: `GET` requests with `Sec-Fetch-Mode: navigate`, or `Accept: text/html` on older browsers. Everything else goes straight to the app, including:
- API calls
- images, scripts and other assets
- websockets
- mobile apps that use the app's API key

Doorman reserves the path prefix `/__doorman/` for its own files and the OK button.

Behaviour to know about:

- **Acknowledgements are per browser.** A user on a phone and a laptop clicks OK on each. Clearing cookies shows the announcements again. The cookie is `doorman_vid` and lasts 400 days.
- **The "Acknowledged" count** in admin is the number of browsers that clicked OK on the current version of the announcement.

## Development

```sh
go test ./...
UPSTREAM_URL=http://localhost:5055 CONFIG_DIR=./config ADMIN_PASSWORD=dev go run ./cmd/doorman
docker build -t doorman:dev .
```

See [ROADMAP.md](ROADMAP.md) for planned features.
