<img src="web/public/icons/icon-192.png" width="96" alt="Printery logo">

# Printery

A self-hosted print server in one Docker container, for homelabs and Raspberry Pis.
Open it from your phone or laptop, upload a file, pick the printer's options and print.
It also scans from network scanners and multifunction printers.
Network printers that speak IPP Everywhere / AirPrint need no driver.

Inside the container: a Go backend with a private `cupsd` (reachable only through a Unix
socket) and a Svelte web app. If you share a printer through AirPrint, the backend passes on
print jobs for that printer only. All state lives in one `/data` volume.

## Quick start

Save this as `docker-compose.yml`:

```yaml
services:
  printery:
    image: bytefoss/printery:latest # or bytefoss/printery:full for Office files
    network_mode: host # needed for mDNS printer discovery
    restart: unless-stopped
    volumes:
      - ./data:/data
```

Then start it:

```sh
docker compose up -d
```

Open `http://<host>:8080`. To update later, run `docker compose pull && docker compose up -d`.

The image is for `amd64`, `arm64` and `arm/v7`. Use `bytefoss/printery:full` to print Office files
(see Office documents); it is much larger. The same images are at `ghcr.io/bytefoss/printery`.

`network_mode: host` is required: printers announce themselves with multicast DNS (mDNS),
which Docker's bridge network does not forward. With host networking the app listens on
port 8080 of the host directly (change it with `PORT`), so there is no `ports:` section.
Host networking works on Linux; on Docker Desktop (Windows/macOS) discovery will not find
printers, but adding a printer by IP address still works.

## First run: create the admin account

The first time you open the page there are no users, so it asks you to create the admin
account (username, password of at least 8 characters). That screen disappears for good once
the account exists. Sessions last 30 days (`SESSION_DAYS`) and are renewed while you use them.
Repeated wrong passwords are slowed down with a growing lockout.

## Adding printers and scanners

Go to **Devices** (admin only). Printers and scanners found on your network are listed under
**Found on your network**; pick one, give it a name such as "Office" and add it. A multifunction
printer is one device that both prints and scans. If your
device is not found (a different subnet or VLAN, mDNS blocked), use **Add by IP address**
and enter its address. Printery asks the device for its capabilities
(paper sizes, two-sided, colour) and shows only what it supports. If the device cannot be
reached you get an error instead of a half-added device. Devices can be renamed and
removed later.

If a printer that is already added can scan but shows no **Scan** button, add it by IP address
again. It keeps its name and settings and gains the scanner.

## Printer settings

Each printer card on **Devices** shows its live state: idle, printing, stopped or offline,
plus any problem the printer reports (out of paper, paper jam, cover open, ink or toner low).
Ink and toner levels appear only when the printer reports them.

Admins also get these buttons per printer:

- **Defaults** sets the options the Print page starts with for this printer (for example
  two-sided and black and white). A person's own last choices still win over them, and an
  option the printer stops supporting is dropped. Page ranges can't be a default.
- **Test page** prints a one-page PDF with the app name, printer name, date and cyan,
  magenta, yellow and black bars. It appears in Jobs like any other job.
- **Driver** lets you use a vendor PPD file for an old printer that doesn't do driverless
  printing (see below).
- **AirPrint** offers the printer to iPhones, iPads and Macs (see Share printers).

### Old printers: vendor PPD

Printers made before about 2012 may not support IPP Everywhere. If the maker publishes a PPD
file for it, upload it under **Driver**, or pick it in the Add dialog when the printer
can't be added driverless at all. It is stored as `DATA_DIR/ppd/<printer id>.ppd` and
the queue is rebuilt with it, also after a restart. Printery ships no drivers and installs
nothing: if the PPD needs a vendor filter program that isn't in the image, CUPS refuses it or
the job fails, and you see CUPS's own message. **Remove** goes back to the driverless driver.

## Printing and jobs

1. Choose **Print**, then pick one or more files (up to 10 per upload).
2. Choose the printer and options: copies, page range (for example `1-3,5`), two-sided,
   colour or black and white, paper size, orientation, pages per sheet, fit to page.
3. Press print. The live queue shows each job moving from queued to printing to done.
   A failed job shows the reason CUPS gave. You can cancel a running job and reprint an old one
   while its file is still kept.

Everyone sees their own jobs; admins can see all of them.

## Scanning

Scanners that speak eSCL (also called AirScan or "driverless scanning") work without a driver;
most network printers sold with AirPrint and a scanner do. Add yours under **Devices**, then open
**Scan**:

1. Pick the source (glass, feeder, or both sides through the feeder), colour, resolution and paper
   size. Only what your scanner supports is offered, and your last choices are remembered on this
   phone or computer.
2. Scan. The glass gives one page at a time; the feeder takes the whole stack. Add more pages or
   remove bad ones. A scan holds up to 200 pages.
3. Save as PDF, JPEG or PNG. Several images come as one ZIP. Black-and-white pages are saved as PNG
   even if you pick JPEG, because JPEG smears sharp text.

One person can use a scanner at a time; others see who is using it. A scan left alone for 10 minutes
is dropped and the scanner is free again.

Nothing is kept: pages live in `/data/scans` while you work, and are deleted a minute after the
download finishes, when you cancel, or when the scan is dropped. Only a log line stays (who, scanner,
pages, format, time). People see their own under **Recent scans**; admins can see everyone's. Scans
don't count toward print quotas.

## On your phone

Printery can be installed like an app. Browsers only allow that over HTTPS, so open it
through a tunnel, `tailscale serve` or your own certificate (see Remote access and HTTPS on
your LAN). Over plain HTTP everything else works, but there is no install button and no
share menu entry.

- **Android (Chrome):** use **Install app** on the page, or the browser's menu. After that
  Printery is in Android's **Share** menu: share a PDF, photo or document from any app and
  the Print page opens with it. If you have to log in first, the file waits up to an hour.
- **iPhone and iPad (Safari):** Share → **Add to Home Screen**. Safari doesn't let web apps
  appear in the share menu; share the printer through AirPrint instead (next section).
- **Take photo** on the Print page opens the camera, for a quick copy of a paper page. It
  needs no installation.

## Share printers with iPhones, iPads and Macs (AirPrint)

Press **AirPrint** on a printer card and switch sharing on. The printer then shows up as
"\<name\> @ Printery" in the print dialog of iPhones, iPads and Macs on the same network, with
nothing to install. This also works for printers that have no AirPrint of their own. It is off
by default and set per printer.

- **Anyone on your network can then print on that printer without logging in.** AirPrint has no
  login.
- Only addresses on the local network are accepted: private addresses and the host's own subnets.
  Never forward `CUPS_PORT` from your router or through a tunnel.
- These jobs appear in Jobs for admins, with the owner "Network (AirPrint)". They don't count
  toward anyone's quota and can't be reprinted, because the app keeps no copy.
- Devices on another subnet or VLAN won't see the printer unless your router forwards mDNS.

Sharing uses port 631, which is open only while a printer is shared. If the host runs its own CUPS,
the switch reports that the port is in use: set `CUPS_PORT` to a free port, such as `6310`, and
restart the container. Phones find the new port by themselves.

## Office documents (full image)

The `full` image adds LibreOffice so you can print Word (DOC, DOCX), Excel (XLS, XLSX),
PowerPoint (PPT, PPTX), OpenDocument (ODT, ODS, ODP) and RTF files. To use it, set
`image: bytefoss/printery:full` in `docker-compose.yml` and run `docker compose up -d`. Each upload is
converted to PDF, one at a time, in a throwaway LibreOffice profile; the PDF is what you
preview and print. A conversion that takes longer than `CONVERT_TIMEOUT` is stopped. The
default image stays small and tells you when a file needs the full image.

## Configuration

Set these in the `environment:` section of the compose file. Empty means default.

| Variable | Default | Meaning |
|---|---|---|
| `PORT` | `8080` | HTTP port (1-65535). |
| `CUPS_PORT` | `631` | Port for printers shared through AirPrint (1-65535, not the same as `PORT`). Open only while a printer is shared. |
| `DATA_DIR` | `/data` | Where the database, uploaded files and scans in progress live. The image sets it; mount a volume there. |
| `MAX_UPLOAD_MB` | `50` | Size limit **per file**, in MB. |
| `CONVERT_TIMEOUT` | `120s` | `full` image only: how long one Office document may take to convert to PDF, between `10s` and `30m`. A conversion that runs longer is stopped and the upload fails. |
| `FILE_RETENTION` | `24h` | How long uploaded files are kept, counted from the upload (not from printing), as a Go duration (`6h`, `72h`). `0` deletes a file right after its job ends (no reprint). |
| `SESSION_DAYS` | `30` | Login lifetime in days (1-3650). |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error`. |
| `CUPS_SERVER` | `/run/cups/cups.sock` | Socket of the private cupsd. Leave it alone unless you know why. |
| `TRUSTED_NETWORKS` | empty | CIDRs that skip login, comma-separated (for example `192.168.1.0/24`). See Trusted networks. |
| `TRUSTED_NETWORKS_USER` | built-in guest | Which `user`-role account requests from trusted networks act as. An admin account is refused at start. |
| `TRUSTED_PROXIES` | empty | Reverse proxies whose `X-Forwarded-For` / `X-Forwarded-Proto` headers are trusted, as CIDRs or IPs. |
| `TLS_CERT_FILE` / `TLS_KEY_FILE` | empty | Serve HTTPS directly with this certificate and key. Set both or neither. |
| `TZ` | `UTC` | Time zone for timestamps and the monthly quota reset (for example `Europe/Berlin`). |
| `GOMEMLIMIT` | unset | Go runtime memory cap, for example `512MiB`. See Raspberry Pi notes. |

An invalid value stops the app at start with a message naming the variable.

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

## Users, quotas and API tokens

The admin adds people under **Users**, as `user` (print, see and cancel their own jobs) or
`admin`. Each person can get a monthly page quota, counted in sheets of paper: two-sided
printing and several pages per sheet use fewer. It resets on the 1st, in `TZ`. A job that would
go over is refused before it reaches the printer, and a job cancelled before it starts printing
gives its pages back. Admins have no quota.

Everyone changes their own password and creates API tokens under **Account** (tap your name).
A token is shown once. Use it for Home Assistant or scripts:

```sh
curl -H "Authorization: Bearer printery_…" http://printer-host:8080/api/v1/jobs
```

The whole API is described at `/api/v1/openapi.json`.

## HTTPS on your LAN

Through a tunnel you already have HTTPS. To serve HTTPS on the LAN directly, mount a certificate
and key you already have (for example from your own CA or Let's Encrypt) read-only, and set
`TLS_CERT_FILE` and `TLS_KEY_FILE` to their paths in the container. The app does not generate
self-signed certificates.

## Limits in this release

- Driverless printers (IPP Everywhere / AirPrint) work out of the box; older ones need a vendor
  PPD (see Printer settings), and some of those also need vendor filters the image doesn't have.
- Accepted files: PDF, JPEG, PNG and plain UTF-8 text. The type is detected from the content,
  not the file name. Encrypted or corrupt PDFs are rejected.
- Office documents need the `full` image (see Office documents).
- Scanning needs an eSCL/AirScan network scanner. USB scanners and ones that need a vendor or SANE
  driver don't work. There is no copying, text recognition (OCR) or saving to a server folder.

## Raspberry Pi notes

The image works on 64-bit (arm64) and 32-bit (armv7) Raspberry Pi OS. Docker picks the right one.

On a 1 GB Pi, set `GOMEMLIMIT` (for example `512MiB`) in the compose `environment:`. Hostile
or very large PDFs can use a lot of memory while being read, and the limit makes Go collect
garbage harder before the kernel kills the container.

## Development

To build the image from source and run it:

```sh
git clone https://github.com/bytefoss/printery && cd printery
docker build -f docker/Dockerfile --target runtime -t bytefoss/printery:latest .
docker compose up -d
```

Compose uses the image you just built. For the full image, use `--target full -t bytefoss/printery:full`
and set that image in `docker-compose.yml`. `docker compose pull` replaces your build with the published one.

Tests:

```sh
go test ./...                 # backend unit tests (add GOARCH=amd64 on Windows if Go defaults to 386)
(cd web && npm ci && npm test)  # frontend tests
docker compose -f docker-compose.test.yml run --rm --build test    # integration tests with a real cupsd
docker compose -f docker-compose.test.yml run --rm --build smoke   # end-to-end: expect "smoke: OK"
# browser test: needs a fresh app each run
docker compose -f docker-compose.test.yml run -d --build --name printery-e2e -p 8080:8080 -e SERVE_ONLY=1 smoke
(cd web && npm ci && npx playwright install chromium && npx playwright test)  # once http://127.0.0.1:8080 answers
docker rm -f printery-e2e
PRINTERY_MDNS_TESTS=1 go test ./internal/discovery/ ./internal/airprint/   # opens real mDNS sockets
```

The `smoke` service starts the app and a fake IPP printer (`ippeveprinter`) in one container
and runs `scripts/smoke.sh BASE_URL PRINTER_URI`: setup, login, add printer, upload a PDF, print,
wait for the job to finish (60 s timeout). Without Docker the `go test ./...` unit tests still run.

## Security notes

Report security problems privately ("Report a vulnerability" on the repository's Security tab)
rather than in a public issue. Printery sends
no telemetry and makes no outside network calls of its own; it only talks to your printers and scanners.

## Licence

Printery is released under the [MIT licence](LICENSE).

## Credits

Icons from [Lucide](https://lucide.dev) ([ISC and MIT licences](web/public/lucide-license.txt)).
