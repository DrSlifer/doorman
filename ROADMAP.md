# Roadmap

Ideas deferred from the v1 design. None of these are built yet.

## Identify users by their Seerr account

v1 tracks acknowledgements per browser with a cookie, so a person on a phone and a laptop acknowledges twice, and clearing cookies shows the announcements again.

Doorman could read Seerr's session cookie and call Seerr's `/api/v1/auth/me` to learn who the user is. Acknowledgements would then follow the person across devices, and the admin page could show which users have seen each announcement.

Open question: the gate only knows the user after they have logged into Seerr. A logged-out visitor either sees the gate before login (falling back to the cookie) or isn't gated until after login.

## Pocket ID (OIDC)

Pocket ID is already running on the server. Two possible uses:

- Admin login through OIDC instead of `ADMIN_PASSWORD`.
- User identity for acknowledgements, as an app-independent alternative to the Seerr idea above.

## One container for several apps

v1 runs one doorman container per app, with a single `UPSTREAM_URL`. A multi-app version would route by hostname to several upstreams and let each announcement target all apps or specific ones, so a message is written once and shown everywhere.

## Forward-auth mode

Instead of proxying traffic, doorman would answer Traefik `forwardAuth`, Caddy `forward_auth` or nginx `auth_request` checks and redirect to the gate page when needed. App traffic would then not pass through doorman at all. This needs the gate page and acknowledgement endpoint served on a domain the cookie can be shared with.
