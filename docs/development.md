# Development

[Back to the README](../README.md)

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
