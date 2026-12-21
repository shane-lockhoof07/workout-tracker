# service-garmin

Garmin Connect for the workout tracker, behind the Go API (nothing else may
call it; the NetworkPolicy enforces that).

- **Per user:** each athlete signs in from the app; `garminconnect` exchanges
  the password (and an MFA code, if the account has one) for a token bundle
  stored under `$GARTH_HOME/user-<id>/` (0700). The password is never stored.
- **Pulls** activities, daily metrics (sleep, HRV, resting heart rate, Body
  Battery, stress, weight) and hydration; pushes hydration back.
- **Imports** a `.fit` file, a Garmin activities CSV, or a full export `.zip`
  when the API route breaks. Archives are read with hard limits (32 MB per
  entry, 1 GB in total, 50,000 entries) and only activity files are
  decompressed.
- **Backfill** runs in the background, one request every two seconds with
  back-off on 429, buffering as it goes so a failure late in a long pull
  loses nothing already fetched.

Field names were taken from live responses, and the tests use captured
payloads, because fixtures with invented names pass while a real sync returns
zeros.

```bash
pip install --require-hashes -r requirements.lock
pip install -r requirements-dev.txt
python -m pytest -q tests
```
