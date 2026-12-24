# Fake Frameo frames

Stillframe's real web server with a fake relay and two fake frames inside, for testing without a real frame.
It has no Frameo address in use, so it cannot reach one. Built on unframeo's own test code, which Stillframe includes.

    ./build.sh <checkout of marekventur/stillframe, branch heic> ./stillframe-fake      # needs Go in PATH
    mkdir -p /tmp/fake && FAKE_DIR=/tmp/fake ./stillframe-fake -port 8897 -config /tmp/fake/frames.json

Open http://127.0.0.1:8897. Friend codes: `1111111111` (Kitchen), `2222222222` (Hall).

- Photos received are written to `$FAKE_DIR`; captions and settings are in the log.
- `touch $FAKE_DIR/offline` disconnects the frames; delete the file to bring them back.
- `FAKE_DELAY=500ms` makes them slower. Access requests are approved at once.
- The frames are empty again after a restart; delete `frames.json` then too.

Tested 2026-12-21 in Chromium. A fake only shows what its authors know about Frameo: real frames may differ.

`build.sh <checkout> <output> stillframe-family` builds the family page the same way, and `run-family.sh` runs it with
everybody paired. It refuses to start a build that is not fake.
