#!/usr/bin/env bash
# End-to-end check: setup -> login -> add printer -> upload -> print -> wait for "done".
# Usage: scripts/smoke.sh BASE_URL PRINTER_URI   (needs curl, jq, openssl)
set -euo pipefail

BASE=${1:?usage: smoke.sh BASE_URL PRINTER_URI}
PRINTER_URI=${2:?usage: smoke.sh BASE_URL PRINTER_URI}
BASE=${BASE%/}
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
FIXTURE=${FIXTURE:-$HERE/../internal/files/testdata/one.pdf}
CSRF='X-Requested-With: printery'

TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
JAR=$TMP/jar
BODY=$TMP/body

# call METHOD PATH EXPECTED_STATUS [curl args...]; leaves the response in $BODY.
call() {
  local method=$1 path=$2 want=$3 got
  shift 3
  got=$(curl -sS -X "$method" -H "$CSRF" -b "$JAR" -c "$JAR" -o "$BODY" -w '%{http_code}' "$@" "$BASE$path")
  if [ "$got" != "$want" ]; then
    echo "smoke: $method $path returned $got, expected $want" >&2
    cat "$BODY" >&2
    echo >&2
    exit 1
  fi
}

echo "smoke: waiting for $BASE/healthz"
for i in $(seq 1 30); do
  curl -fsS -o /dev/null "$BASE/healthz" 2>/dev/null && break
  [ "$i" = 30 ] && { echo "smoke: /healthz not ready after 30 s" >&2; exit 1; }
  sleep 1
done

USER_NAME=smoke
PASS=$(openssl rand -hex 16)
CREDS=$(jq -n --arg u "$USER_NAME" --arg p "$PASS" '{username:$u,password:$p}')

call POST /api/v1/setup 201 -H 'Content-Type: application/json' -d "$CREDS"
call POST /api/v1/auth/login 200 -H 'Content-Type: application/json' -d "$CREDS"
call GET /api/v1/me 200

call GET /api/v1/scanners 200
jq -e '. == []' "$BODY" >/dev/null || { echo "smoke: expected no scanners, got $(cat "$BODY")" >&2; exit 1; }
call POST /api/v1/scans 404 -H 'Content-Type: application/json' -d '{"scanner_id":"nope"}'

call POST /api/v1/printers 201 -H 'Content-Type: application/json' \
  -d "$(jq -n --arg uri "$PRINTER_URI" '{name:"Smoke",uri:$uri}')"
PRINTER_ID=$(jq -er .id "$BODY")

call POST /api/v1/files 201 -F "file=@$FIXTURE;type=application/pdf"
FILE_ID=$(jq -er '.[0].id' "$BODY")

call POST /api/v1/jobs 201 -H 'Content-Type: application/json' \
  -d "$(jq -n --arg p "$PRINTER_ID" --arg f "$FILE_ID" '{printer_id:$p,file_ids:[$f],options:{copies:1}}')"
JOB_ID=$(jq -er '.[0].id' "$BODY")
echo "smoke: job $JOB_ID submitted"

for _ in $(seq 1 30); do
  call GET /api/v1/jobs 200
  state=$(jq -er --argjson id "$JOB_ID" '.[] | select(.id==$id) | .state' "$BODY")
  case $state in
    done) echo "smoke: OK"; exit 0 ;;
    failed | cancelled)
      echo "smoke: job $JOB_ID ended $state: $(jq -r --argjson id "$JOB_ID" '.[] | select(.id==$id) | .reason' "$BODY")" >&2
      exit 1 ;;
  esac
  sleep 2
done
echo "smoke: job $JOB_ID still '$state' after 60 s" >&2
exit 1
