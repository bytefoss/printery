# Printery: new name, new logo, first Docker Hub release

Changes sections 8 and 9 of `2026-12-14-onlineprinter-design.md` where they differ. Everything else there stands.

## 1. Intent

OnlinePrinter becomes **Printery**: one real English word for a place where printing is done, so people
understand the app from its name. It then gets its first public release on Docker Hub, so installing it no
longer means building it from source. It is published by ByteFOSS, the owner's open source organisation.

## 2. Goals and non-goals

Goals:
- No trace of the old name in the app, the code, the image or the README.
- A logo that works at 16 px, in one colour, in light and dark.
- A tagged version produces tested images for PCs, 64-bit Pis and 32-bit Pis without manual steps.

Non-goals:
- Migrating old installs. Nothing was ever published and the test installs are gone.
- Rewriting the dated plans and designs under `docs/superpowers`. They stay as a record, old name included.
- Renaming the project folder on the owner's PC.
- A website, a Helm chart, app store listings.

## 3. The rename

| What | Old | New |
|---|---|---|
| Name people see | OnlinePrinter | Printery |
| Go module and imports | `onlineprinter` | `github.com/bytefoss/printery` |
| Command and binary | `cmd/onlineprinter`, `/usr/local/bin/onlineprinter` | `cmd/printery`, `/usr/local/bin/printery` |
| Database file | `/data/onlineprinter.db` | `/data/printery.db` |
| Request header against cross-site requests | `X-Requested-With: onlineprinter` | `X-Requested-With: printery` |
| AirPrint name | `Office @ OnlinePrinter` | `Office @ Printery` |
| AirPrint ID seed | `onlineprinter-airprint:` | `printery-airprint:` |
| Name sent to printers | `onlineprinter` | `printery` |
| Web package | `onlineprinter-web` | `printery-web` |
| Compose service and local image | `onlineprinter`, `onlineprinter:dev` | `printery`, `printery:dev` |

The header changes in the server, the web app, the tests and `scripts/smoke.sh` together, or every save fails.

Done when a case-insensitive search for `onlineprinter` outside `docs/superpowers` finds nothing, and the Go
tests, web tests and builds for amd64, arm64 and armv7 pass.

## 4. The logo

Logo C, "Over the air": a page whose top-right corner is a wireless signal.

Geometry on a 256 grid: a page from (52, 24) to (204, 232) with 16-unit corners, except the top-right one, which
is square. Two quarter rings are cut out around that corner, from radius 30 to 48 and from 78 to 98.

- `web/public/icons/logo.svg` is the master. It is also the favicon. The README header uses `icon-192.png`, because the SVG turns white with the reader's OS theme and would vanish on a light page.
- The app's header, sidebar, login and setup screens show the mark in place of the printer icon. It takes the
  text colour, so it works in both themes. The printer icon stays wherever it means a printer.
- `scripts/gen-icons` draws the same geometry with smooth edges and rewrites the four existing PNG icons:
  white on the app's near-black. File names stay the same.
- Under a phone's icon the name is "Printery", which fits.
- Before it is final, compare it at 16 px with common casting and Wi-Fi icons. If it reads as "cast to TV",
  change the ring widths, not the idea.

## 5. Before the first release

1. **Printer switched off.** Today the job says "printing" for as long as the printer is away, because CUPS
   keeps retrying. It will say **queued**, with "Waiting for the printer. Check that it's on and connected.",
   and go back to "printing" by itself when the printer returns. Cancelling a queued job gives its pages back
   to the user's quota; if the printer went away halfway through, that includes sheets already printed.
   The rule must rest on the reasons CUPS reports, which have to be captured from a real run first, not on the
   English message.
2. **Two Office tests** fail when run as root. The tests are fixed, not the app: the fake converter has to be
   in a folder the unprivileged user can reach.
3. **Licence:** MIT, "Copyright (c) 2026 ByteFOSS". The Lucide notice stays in the README.
4. **One browser test** (Playwright) against the container: setup, login, upload, print.

## 6. Building and publishing

Two GitHub Actions workflows:

- **Test**, on every push and pull request: Go vet and tests, web tests, the integration tests in the
  Dockerfile's `test` target, the smoke test, and the browser test. Independent jobs run side by side.
- **Release**, on a version tag such as `v0.1.0`: runs Test first, then builds both variants for `amd64`,
  `arm64` and `arm/v7` and pushes them. A failed test publishes nothing.

Tags:

| Variant | Tags | Contents |
|---|---|---|
| normal | `0.1.0`, `0.1`, `latest` | printing and scanning |
| full | `0.1.0-full`, `0.1-full`, `full` | plus LibreOffice for Office files |

- The web and Go stages run on the build machine's own processor and Go cross-compiles. Only the package
  installs run emulated. The three base images exist for all three processors, and the Go code already
  compiles for them.
- Images go to Docker Hub and to GitHub's registry (the original design's goal). Names:
  `bytefoss/printery` on Docker Hub and `ghcr.io/bytefoss/printery` on GitHub. The code is at
  `github.com/bytefoss/printery`.
- The Docker Hub token lives only in GitHub's encrypted secrets. The owner puts it there.
- The README's quick start changes from "build it yourself" to the published image in the release commit, not
  earlier. The README also gains the guides for reaching it from outside with Cloudflare Tunnel or Tailscale.

## 7. Release order

1. Rename and logo, merged to `main`.
2. Section 5 fixes, workflows and guides, merged to `main`.
3. The owner creates `bytefoss` on Docker Hub (no public account by that name was found on 2026-12-24) and the public
   repository `bytefoss/printery` on GitHub, and stores the token there.
4. First push to GitHub. All tests must pass there; this is also the first real build of the Dockerfile.
5. Tag `v0.1.0`. Install it on the Pi from Docker Hub.
6. On the Pi: print on paper on the HP, save a scan to a phone, run the normal image on a 32-bit system if one is
   available. Then remove everything from the Pi.
7. Tag `v1.0.0` once step 6 is clean.

Pushing, tagging and publishing each wait for the owner's yes.

## 8. Approaches

- **Rename everything (chosen)** or only what people see. Changing only the visible name is less work now, but
  leaves the old name in paths, the database and every import, and it gets harder once people have installs.
- **GitHub Actions (chosen)** or building on the owner's PC or Pi. The PC has no Docker, and a Pi would be slow
  and leave files behind. Actions is free for public repositories and gives anyone a visible build record.
- **0.1.0 first (chosen)** or straight to 1.0.0. Saving a scan and printing on paper with the new CUPS are still
  unproven on real hardware, so 1.0.0 would promise too much.

## 9. Decided, and called

Decided by the owner: the name Printery; publishing under `bytefoss` on GitHub and Docker Hub.

Called here, open to change: logo C, MIT, `0.1.0` first, GitHub's registry as a second home, "queued" for a
printer that is off.

Known limits: a small 3D-printing file manager on GitHub shares the name. No professional trademark search was done.
