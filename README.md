<img src="web/public/icons/icon-192.png" width="96" alt="Printery logo">

# Printery

A self-hosted print and scan server in one Docker container, for homelabs and Raspberry Pis.
Open it from your phone or laptop, upload a file, pick the printer's options and print.

![The Devices page on a computer: two printers with their status, ink levels and actions](docs/images/devices.png)

<p>
  <img src="docs/images/phone-print.png" width="280" alt="The Print page on a phone, with the printer's options and a preview of two pages on one sheet">
  <img src="docs/images/phone-jobs.png" width="280" alt="The Jobs page on a phone, with printing, waiting and finished jobs">
</p>

## Features

- **Print from any browser:** PDF, JPEG, PNG and text, with the options your printer really has.
- **Preview** of the sheets that will come out, updated as you change the options.
- **No drivers** for network printers that speak IPP Everywhere / AirPrint. Most are found automatically.
- **Scan** from network scanners and multifunction printers to PDF, JPEG or PNG.
- **Works like an app on your phone:** install it (over HTTPS), share files to it from Android, or take a photo of a page.
- **AirPrint for every printer:** share one with iPhones, iPads and Macs, even if it has no AirPrint itself.
- **Live status:** job progress, ink levels, and problems such as an empty paper tray.
- **Users with monthly page quotas,** optional login-free printing at home, and API tokens for scripts.
- **Office files** (Word, Excel, PowerPoint, OpenDocument) with the larger `full` image.
- **Light and private:** runs on a Raspberry Pi, keeps everything in one folder, sends no telemetry.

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

Open `http://<host>:8080` and **create the admin account right away**: until it exists, anyone who can
reach the page can create it. Then add your printer under **Devices**.

To update later, run `docker compose pull && docker compose up -d`.

The image is for `amd64`, `arm64` and `arm/v7`. Use `bytefoss/printery:full` to print
[Office files](docs/guide.md#office-documents-full-image); it is much larger. The same images are at
`ghcr.io/bytefoss/printery`.

`network_mode: host` is required: printers announce themselves with multicast DNS (mDNS),
which Docker's bridge network does not forward. With host networking the app listens on
port 8080 of the host directly (change it with [`PORT`](docs/configuration.md)), so there is no `ports:` section.
Host networking works on Linux; on Docker Desktop (Windows/macOS) discovery will not find
printers, but adding a printer by IP address still works.

### The admin account

The first time you open the page there are no users, so it asks you to create the admin
account (username, password of at least 8 characters). That screen disappears for good once
the account exists. Sessions last 30 days (`SESSION_DAYS`) and are renewed while you use them.
Repeated wrong passwords are slowed down with a growing lockout.

## Documentation

- [User guide](docs/guide.md): printers, scanning, phones, AirPrint, Office files, users and API tokens
- [Configuration](docs/configuration.md): every setting, and notes for small Raspberry Pis
- [Remote access](docs/remote-access.md): Cloudflare Tunnel, Tailscale, trusted networks and HTTPS
- [Development](docs/development.md): build from source and run the tests

## Limits in this release

- Driverless printers (IPP Everywhere / AirPrint) work out of the box; older ones need a vendor
  PPD (see [Old printers](docs/guide.md#old-printers-vendor-ppd)), and some of those also need vendor filters the image doesn't have.
- Accepted files: PDF, JPEG, PNG and plain UTF-8 text. The type is detected from the content,
  not the file name. Encrypted or corrupt PDFs are rejected.
- Office documents need the `full` image (see [Office documents](docs/guide.md#office-documents-full-image)).
- Scanning needs an eSCL/AirScan network scanner. USB scanners and ones that need a vendor or SANE
  driver don't work. There is no copying, text recognition (OCR) or saving to a server folder.

## How it works

Inside the container: a Go backend with a private `cupsd` (reachable only through a Unix
socket) and a Svelte web app. If you share a printer through AirPrint, the backend passes on
print jobs for that printer only. All state lives in one `/data` volume.

## Security notes

Report security problems privately ("Report a vulnerability" on the repository's Security tab)
rather than in a public issue. Printery sends
no telemetry and makes no outside network calls of its own; it only talks to your printers and scanners.

## Licence

Printery is released under the [MIT licence](LICENSE).

## Credits

Icons from [Lucide](https://lucide.dev) ([ISC and MIT licences](web/public/lucide-license.txt)).
