# Remote access, trusted networks and HTTPS

[Back to the README](../README.md)

## Remote access

Printery has its own login, so it is safe to expose in principle, but do not rely on a
single password alone: put it behind a second layer, and never forward port 8080 from your router.

**Create the admin account before exposing the app through any tunnel.** Until the first
admin exists, anyone who can reach the app can claim admin.

**Cloudflare Tunnel.** Run `cloudflared` on the same host and point a public hostname at
`http://localhost:8080`. Add a Cloudflare Access policy to that hostname so only you and the
people you choose get as far as the login page.

**Tailscale.** Install Tailscale on the host and on your phone, then use
`http://<host's tailnet name>:8080`. Nothing is exposed to the internet, and only devices in
your tailnet can connect. (`tailscale serve` can add HTTPS in front.)

Rely on the tunnel's own access control in front of the app (Cloudflare Access, or Tailscale
ACLs and `tailscale serve`) rather than on the login alone.

**Tell the app about its proxy.** A tunnel or reverse proxy makes every visitor arrive from the
proxy's address. Set `TRUSTED_PROXIES` to that address (for `cloudflared` or `tailscale serve`
on the same host: `TRUSTED_PROXIES=127.0.0.1`). The app then reads each visitor's real address
from `X-Forwarded-For`, so the login lockout applies to the person guessing wrong, not to
everyone. It also marks the session cookie `Secure` when the proxy reports HTTPS. Without it,
everyone behind the proxy shares one lockout.

## Trusted networks

With `TRUSTED_NETWORKS=192.168.1.0/24`, phones on your home network can print without logging
in. They act as a built-in account, "Guest (trusted network)", which can print and see its own
jobs and nothing else. It is never an admin: admin pages always need a real login, and a
**Log in** button stays available. The admin can give the guest a page quota like anyone else,
or point the bypass at another `user` account with `TRUSTED_NETWORKS_USER`.

A request that came through Cloudflare or Tailscale (it carries `Cf-Connecting-Ip`, `Cf-Ray`,
`Tailscale-User-Login` or `Tailscale-Funnel-Request`) is never treated as local, even if the tunnel runs on a trusted
machine. If you also use a plain reverse proxy, set `TRUSTED_PROXIES` too: otherwise every
visitor looks like the proxy, and if the proxy's address is inside `TRUSTED_NETWORKS`, the
whole internet would print as the guest. A declared proxy must send `X-Forwarded-For`; a request
from it without one is never treated as local.

## HTTPS on your LAN

Through a tunnel you already have HTTPS. To serve HTTPS on the LAN directly, mount a certificate
and key you already have (for example from your own CA or Let's Encrypt) read-only, and set
`TLS_CERT_FILE` and `TLS_KEY_FILE` to their paths in the container. The app does not generate
self-signed certificates.
