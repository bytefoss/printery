# Configuration

[Back to the README](../README.md)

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
| `TRUSTED_NETWORKS` | empty | CIDRs that skip login, comma-separated (for example `192.168.1.0/24`). See [Trusted networks](remote-access.md#trusted-networks). |
| `TRUSTED_NETWORKS_USER` | built-in guest | Which `user`-role account requests from trusted networks act as. An admin account is refused at start. |
| `TRUSTED_PROXIES` | empty | Reverse proxies whose `X-Forwarded-For` / `X-Forwarded-Proto` headers are trusted, as CIDRs or IPs. |
| `TLS_CERT_FILE` / `TLS_KEY_FILE` | empty | Serve HTTPS directly with this certificate and key. Set both or neither. |
| `TZ` | `UTC` | Time zone for timestamps and the monthly quota reset (for example `Europe/Berlin`). |
| `GOMEMLIMIT` | unset | Go runtime memory cap, for example `512MiB`. See [Raspberry Pi notes](#raspberry-pi-notes). |

An invalid value stops the app at start with a message naming the variable.

## Raspberry Pi notes

The image works on 64-bit (arm64) and 32-bit (armv7) Raspberry Pi OS. Docker picks the right one.

On a 1 GB Pi, set `GOMEMLIMIT` (for example `512MiB`) in the compose `environment:`. Hostile
or very large PDFs can use a lot of memory while being read, and the limit makes Go collect
garbage harder before the kernel kills the container.
