# User guide

[Back to the README](../README.md)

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
  printing (see [below](#old-printers-vendor-ppd)).
- **AirPrint** offers the printer to iPhones, iPads and Macs (see [Share printers](#share-printers-with-iphones-ipads-and-macs-airprint)).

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
   If the printer is switched off, the job waits and says so.
   A failed job shows the reason CUPS gave. You can cancel a running job and reprint an old one
   while its file is still kept.

Everyone sees their own jobs; admins can see all of them.

### Preview

Once a file is uploaded, the Print page shows the sheets that will come out, one side at a time, and
how many sheets that is. It follows the options as you change them: page range, copies, two-sided,
paper size, orientation, pages per sheet, black and white and fit to page. With several files, pick
the one to look at under **File**. If the file you uploaded is over 10 MB, the preview waits until you
press **Show preview**, to save time and mobile data.

A page range always means pages of the document, also with several pages per sheet.

The paper can differ a little, because the printer may shift or scale pages slightly. Some printers
lay out photos themselves, so a photo may differ more.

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
through a tunnel, `tailscale serve` or your own certificate (see
[Remote access](remote-access.md) and [HTTPS on your LAN](remote-access.md#https-on-your-lan)). Over plain HTTP everything else works, but there is no install button and no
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
the switch reports that the port is in use: set [`CUPS_PORT`](configuration.md) to a free port, such as `6310`, and
restart the container. Phones find the new port by themselves.

## Office documents (full image)

The `full` image adds LibreOffice so you can print Word (DOC, DOCX), Excel (XLS, XLSX),
PowerPoint (PPT, PPTX), OpenDocument (ODT, ODS, ODP) and RTF files. To use it, set
`image: bytefoss/printery:full` in `docker-compose.yml` and run `docker compose up -d`. Each upload is
converted to PDF, one at a time, in a throwaway LibreOffice profile; the PDF is what you
preview and print. A conversion that takes longer than `CONVERT_TIMEOUT` is stopped. The
default image stays small and tells you when a file needs the full image.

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
