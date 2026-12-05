#!/bin/sh
# Run doorman as PUID:PGID so files in /config belong to the host user.
set -e

PUID="${PUID:-1000}"
PGID="${PGID:-1000}"
CONFIG_DIR="${CONFIG_DIR:-/config}"

if [ "$(id -u)" = "0" ]; then
  mkdir -p "$CONFIG_DIR"
  chown -R "$PUID:$PGID" "$CONFIG_DIR"
  exec su-exec "$PUID:$PGID" /usr/local/bin/doorman "$@"
fi

# Already running as a non-root user (for example via `user:` in compose).
exec /usr/local/bin/doorman "$@"
