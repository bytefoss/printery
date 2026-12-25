FROM --platform=$BUILDPLATFORM node:22-alpine AS web
WORKDIR /src/web
COPY web/ ./
RUN npm ci && npm run build

# cross-compiles: the web and Go builds run natively, without emulation
FROM --platform=$BUILDPLATFORM golang:1.26-trixie AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist web/dist
ARG TARGETOS TARGETARCH TARGETVARIANT
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOARM=${TARGETVARIANT#v} go build -trimpath -ldflags "-s -w" -o /out/printery ./cmd/printery

FROM golang:1.26-trixie AS test
RUN apt-get update \
    && apt-get install -y --no-install-recommends cups cups-client cups-filters cups-ipp-utils poppler-utils dbus avahi-daemon \
    && apt-get clean && find /var/lib/apt/lists -type f -delete
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN mkdir -p /run/cups /run/dbus && printf "ErrorLog stderr\nAccessLog /dev/null\nPageLog /dev/null\n" >> /etc/cups/cups-files.conf
# -p 1: several packages start cupsd on the same socket
# ippeveprinter does not start without Avahi
# -v: shows what TestSheetsMatchTheFilter measured, also when it passes
CMD ["sh", "-c", "dbus-daemon --system --fork && avahi-daemon -D --no-chroot --no-drop-root && go test -v -tags integration -count=1 -p 1 ./..."]

# Not older than Debian 13: the CUPS in 12 crashes when a printer is removed while it is still being set up.
FROM debian:trixie-slim AS runtime
RUN apt-get update \
    && apt-get install -y --no-install-recommends cups cups-client cups-filters tini ca-certificates \
    && apt-get clean && find /var/lib/apt/lists -type f -delete
COPY docker/cupsd.conf /etc/cups/cupsd.conf
RUN printf "ErrorLog stderr\nAccessLog /dev/null\nPageLog /dev/null\n" >> /etc/cups/cups-files.conf
COPY --from=build /out/printery /usr/local/bin/printery
ENV DATA_DIR=/data
VOLUME /data
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s CMD ["/usr/local/bin/printery", "healthcheck"]
ENTRYPOINT ["tini", "--", "/usr/local/bin/printery"]

# full: runtime plus LibreOffice (no GUI, no Java) for Word, Excel, PowerPoint, OpenDocument and RTF.
FROM runtime AS full
RUN apt-get update \
    && apt-get install -y --no-install-recommends libreoffice-writer-nogui libreoffice-calc-nogui \
       libreoffice-impress-nogui fonts-liberation2 fonts-dejavu-core \
    && apt-get clean && find /var/lib/apt/lists -type f -delete
# LibreOffice wants a writable home; each conversion still gets its own throwaway profile.
ENV HOME=/tmp

# Smoke target: runtime plus a fake printer and curl/jq. Run via docker-compose.test.yml.
FROM runtime AS smoke
RUN apt-get update \
    && apt-get install -y --no-install-recommends cups-ipp-utils curl jq openssl bash dbus avahi-daemon \
    && apt-get clean && find /var/lib/apt/lists -type f -delete
COPY scripts/ /smoke/scripts/
COPY internal/files/testdata/one.pdf /smoke/internal/files/testdata/one.pdf
ENTRYPOINT ["tini", "--", "/smoke/scripts/smoke-entry.sh"]
