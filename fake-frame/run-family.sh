#!/bin/bash
# Runs the family page with fake frames only, for trying it out. It needs, in
# its own directory: family-fake, built with
#   build.sh <stillframe checkout> family-fake stillframe-family
# and family.json, or it uses the example people. Every start wipes the fake
# frame's photos and pairs everybody again except the last person, who is left
# for trying /einrichten with the code 1111111111.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")"
umask 077
port="${PORT:?}" host="${SITE_HOST:?}" password="${TRIAL_PASSWORD:-familie-test-123}"

# The fake build refuses to run without FAKE_DIR. A real one would not, and must
# never be started here.
if ! out=$(FAKE_DIR='' ./family-fake -hash-password <<<"$password" 2>&1) && [[ $out == *"this is the fake build"* ]]; then :; else
  echo "family-fake is not a fake build; not starting it" >&2
  exit 1
fi

people=family.json
if [ ! -s "$people" ]; then
  mkdir -p data
  people=data/example.json
  echo '{"viewer":"anna","people":[{"id":"anna","name":"Anna"},{"id":"bernd","name":"Bernd"},{"id":"clara","name":"Clara"}]}' > "$people"
fi

rm -rf data/got data/state/pairings data/state/sent.json
mkdir -p data/got
[ ! -d older ] || export FAKE_SEED="$PWD/older" # Photos that are on the frame from the start.
export FAKE_DIR="$PWD/data/got" FAKE_DELAY="${FAKE_DELAY:-1s}"
# Kept, because a new hash logs every device out.
[ -s data/hash ] || ./family-fake -hash-password <<<"$password" > data/hash
(
  sleep 2
  call() { curl -sS --max-time 60 -H "Host: $host" "$@"; }
  cookie=$(call -D - -o /dev/null --data-urlencode "password=$password" "http://127.0.0.1:$port/login" | sed -n 's/^Set-Cookie: \([^;]*\).*/\1/ip')
  for id in $(grep -oP '"id": *"\K[^"]+' "$people" | head -n -1); do
    call -H "Cookie: $cookie" -d '{"code":"1111111111"}' "http://127.0.0.1:$port/api/pairings/$id"
  done
  call -H "Cookie: $cookie" -d '{"manage":true}' "http://127.0.0.1:$port/api/access"
) &
exec ./family-fake -port "$port" -host "$host" -family "$people" -password-hash data/hash -state data/state -setup
