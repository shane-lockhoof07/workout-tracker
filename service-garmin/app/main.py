"""HTTP wrapper around the Garmin client.

The Go API calls this; nothing else should. It holds credentials and tokens so
they stay out of the main application.
"""

from __future__ import annotations

import logging
import zipfile
import os
import shutil
import threading
from typing import Any

from fastapi import FastAPI, File, HTTPException, UploadFile
from pydantic import BaseModel

from . import foods, google_calendar, importer, notify, withings
from .client import TOKEN_ROOT, GarminClient

logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(message)s")
log = logging.getLogger(__name__)

app = FastAPI(title="service-garmin")
app.include_router(withings.router)
app.include_router(google_calendar.router)
app.include_router(notify.router)
app.include_router(foods.router)

# One session per user, not one per service.
#
# Both accounts are separate Garmin logins with separate tokens. A single
# shared client would let the second login overwrite the first, and every sync
# afterwards would return that account's activities for both users — the wrong
# person's training data, with nothing in the logs to reveal it.
_clients: dict[int, GarminClient] = {}
_clients_lock = threading.Lock()

# Backfill buffers are per user for the same reason: two concurrent backfills
# sharing one buffer would interleave, and each drain would hand the Go API a
# mix of both accounts' activities.
_backfill_lock = threading.Lock()
_backfill_buffers: dict[int, list[dict[str, Any]]] = {}


def client_for(user_id: int) -> GarminClient:
    """The session for one user, created on first use."""
    with _clients_lock:
        c = _clients.get(user_id)
        if c is None:
            c = GarminClient(user_id)
            _clients[user_id] = c
        return c


def authed(user_id: int) -> GarminClient:
    """The session for one user, or 401 when it cannot be resumed."""
    c = client_for(user_id)
    if not c.resume():
        raise HTTPException(401, f"user {user_id} is not connected to Garmin")
    return c


def check_token_storage() -> dict[str, Any]:
    """Prove the token volume is writable before anyone tries to log in.

    A login that cannot persist still succeeds in memory, so without this
    check the first symptom is a connection vanishing on the next redeploy —
    days later, and looking like the deployment broke Garmin. Failing loudly
    at startup turns a confusing recurring problem into one log line.
    """
    probe = os.path.join(TOKEN_ROOT, ".write-probe")
    try:
        os.makedirs(TOKEN_ROOT, exist_ok=True)
        with open(probe, "w") as fh:
            fh.write("ok")
        os.remove(probe)
    except OSError as e:
        log.error(
            "TOKEN STORAGE NOT WRITABLE: %s (%s). Logins will appear to work "
            "but will be lost on every restart. Running as uid %d gid %d — "
            "check the volume mount and its ownership.",
            TOKEN_ROOT, e, os.getuid(), os.getgid())
        return {"writable": False, "path": TOKEN_ROOT, "error": str(e)}

    log.info("token storage %s is writable (uid %d)", TOKEN_ROOT, os.getuid())
    return {"writable": True, "path": TOKEN_ROOT}


@app.on_event("startup")
def startup() -> None:
    check_token_storage()

    # Resume whatever token directories exist. Which users those are is the Go
    # API's business, so discover them from disk rather than assuming ids.
    found = 0
    failed: list[int] = []
    if os.path.isdir(TOKEN_ROOT):
        for entry in sorted(os.listdir(TOKEN_ROOT)):
            if not entry.startswith("user-"):
                continue
            try:
                uid = int(entry.removeprefix("user-"))
            except ValueError:
                continue
            c = client_for(uid)
            if c.resume():
                log.info("resumed Garmin session for user %d", uid)
                found += 1
            elif c.token_persisted():
                # A token is sitting right there and did not load. That is a
                # different problem from never having logged in, and saying
                # "no Garmin tokens" about it sends people to reconnect when
                # the reconnect is not what is broken.
                failed.append(uid)

    if failed:
        log.error(
            "user(s) %s have a token on disk that would not load — expired, "
            "revoked, or written by an incompatible library version. They need "
            "to reconnect through the UI. See the 'no usable token' lines above "
            "for the reason Garmin gave.",
            failed)
    if not found and not failed:
        log.warning("no Garmin tokens — POST /login?user_id=N before syncing")


class LoginRequest(BaseModel):
    email: str | None = None
    password: str | None = None


@app.get("/health")
def health(user_id: int | None = None) -> dict[str, Any]:
    """Service health, plus one user's token status when asked.

    user_id is optional here alone: a liveness probe has no user, and a
    connection check has one.
    """
    if user_id is None:
        # Retry anyone whose session is not live before reporting.
        #
        # resume() caches its outcome in c.api, and a client that failed
        # because no token existed yet stays failed forever — so a user who
        # connects *after* the pod started was reported as disconnected until
        # the next restart, while asking about them directly said connected.
        # That contradiction is what made this look like the token had not
        # persisted when it had.
        #
        # Cheap: resume() returns immediately when the session is already live,
        # so this only does work for users who are actually disconnected.
        with _clients_lock:
            candidates = list(_clients.values())
        for c in candidates:
            if c.api is None:
                c.resume()

        with _clients_lock:
            connected = sorted(uid for uid, c in _clients.items() if c.api is not None)
            # Which of those would survive a restart. A user who is connected
            # but not persisted is the case worth knowing about before the
            # next redeploy rather than after it.
            at_risk = sorted(
                uid for uid, c in _clients.items()
                if c.api is not None and not c.token_persisted())
            # Users with a token on disk that is not producing a session.
            # Without this, "connected_users: []" alongside two token files
            # reads as "nobody logged in", which is the wrong diagnosis and
            # sends people to reconnect rather than to the reason it failed.
            stale = sorted(
                uid for uid, c in _clients.items()
                if c.api is None and c.token_persisted())
        out = {"status": "ok", "connected_users": connected,
               "token_storage": check_token_storage()}
        if stale:
            out["stale_token_users"] = stale
            out["warning"] = (
                f"user(s) {stale} have a token on disk that will not load — "
                "they need to reconnect through the UI")
        if at_risk:
            out["at_risk_users"] = at_risk
            out["warning"] = (
                f"user(s) {at_risk} are connected but have no token on disk — "
                "they will disconnect on the next restart")
        return out
    return {"status": "ok", "user_id": user_id, **client_for(user_id).token_status()}


@app.post("/login")
def login(req: LoginRequest, user_id: int) -> dict[str, Any]:
    """Connect one user's Garmin account.

    Credentials fall back to the environment only for user 1. Two accounts
    cannot share one set of credentials, and silently logging user 2 in as
    user 1 would attribute someone else's training to them.
    """
    email = req.email
    password = req.password
    # Credentials come from the account's owner, through the app, every
    # time: there is no fallback to anything configured on the server.
    if not email or not password:
        raise HTTPException(400, "email and password required")
    try:
        result = client_for(user_id).login(email, password)
    except Exception as e:  # noqa: BLE001
        # Garmin's failure messages are the most useful diagnostic available,
        # so pass them through rather than flattening to "login failed".
        raise HTTPException(401, f"Garmin login failed: {e}") from e

    # A 200 with mfa_required is not an error — the caller now prompts for the
    # code and posts it to /login/mfa.
    return result


class MFARequest(BaseModel):
    code: str


@app.post("/login/mfa")
def login_mfa(req: MFARequest, user_id: int) -> dict[str, Any]:
    """Finish a login that is waiting on an MFA code."""
    if not req.code.strip():
        raise HTTPException(400, "a code is required")
    try:
        return client_for(user_id).submit_mfa(req.code)
    except Exception as e:  # noqa: BLE001
        raise HTTPException(401, f"MFA failed: {e}") from e


@app.post("/logout")
def logout(user_id: int) -> dict[str, Any]:
    """Disconnect one user: drop the session and delete their tokens."""
    c = client_for(user_id)
    c.api = None
    c.username = None
    removed = False
    if os.path.isdir(c.token_dir):
        shutil.rmtree(c.token_dir, ignore_errors=True)
        removed = True
    with _clients_lock:
        _clients.pop(user_id, None)
    log.info("user %d disconnected from Garmin", user_id)
    return {"authenticated": False, "user_id": user_id, "tokens_removed": removed}


@app.get("/activities")
def activities(user_id: int, days: int = 30, limit: int = 100) -> dict[str, Any]:
    client = authed(user_id)
    out = client.activities(start=0, limit=limit)

    # Strength sessions carry per-set data worth pulling, but it is an extra
    # request each — only fetch for the sessions that have it.
    for a in out:
        if a["sport"] == "strength" and a.get("garmin_activity_id"):
            sets = client.strength_sets(a["garmin_activity_id"])
            if sets:
                a["strength_sets"] = sets
        client.add_legs(a)
    return {"activities": out, "count": len(out)}


@app.get("/laps")
def laps(user_id: int, activity_id: int) -> dict[str, Any]:
    try:
        return {"laps": authed(user_id).laps(activity_id)}
    except HTTPException:
        raise
    except Exception as e:  # noqa: BLE001
        log.warning("could not read the laps of activity %s: %s", activity_id, e)
        raise HTTPException(502, "Garmin did not give this activity's laps. Try again later.") from e


@app.get("/gear")
def gear(user_id: int) -> dict[str, Any]:
    try:
        return {"gear": authed(user_id).gear()}
    except HTTPException:
        raise
    except Exception as e:  # noqa: BLE001
        log.warning("could not read the gear of user %d: %s", user_id, e)
        raise HTTPException(502, "Garmin did not give the gear. Try again later.") from e


@app.get("/recording")
def recording(user_id: int, activity_id: int) -> dict[str, Any]:
    try:
        return authed(user_id).recording(activity_id)
    except HTTPException:
        raise
    except Exception as e:  # noqa: BLE001
        log.warning("could not read the recording of activity %s: %s", activity_id, e)
        raise HTTPException(502, "Garmin did not give this activity's recording. Try again later.") from e


@app.get("/daily")
def daily(user_id: int, days: int = 30) -> dict[str, Any]:
    client = authed(user_id)
    rows = client.daily_metrics(days=days)
    return {"metrics": rows, "count": len(rows)}


class HydrationBody(BaseModel):
    user_id: int
    value_ml: float
    # 'YYYY-MM-DDThh:mm:ss'. Garmin files the entry under this timestamp's
    # own date, so a late-evening drink lands on the right day.
    timestamp: str | None = None
    cdate: str | None = None
    # When true, report what would be sent and touch nothing. The hydration
    # log is additive and has no undo beyond a compensating negative, so
    # being able to rehearse a write is worth the flag.
    dry_run: bool = False


@app.get("/hydration")
def hydration(user_id: int, cdate: str) -> dict[str, Any]:
    """The day's hydration total as Garmin holds it.

    The Go API reads this both to show on the page and to reconcile before
    pushing — a write whose response was lost is otherwise indistinguishable
    from one that never happened.
    """
    client = authed(user_id)
    return {
        "user_id": user_id,
        "date": cdate,
        "total_ml": client.hydration_total_ml(cdate),
    }


@app.post("/hydration")
def add_hydration(body: HydrationBody) -> dict[str, Any]:
    """Append to Garmin's hydration log.

    Additive, with no de-duplication on Garmin's side: calling this twice
    with the same value adds it twice. The caller owns idempotency.
    """
    if body.dry_run:
        log.info("hydration dry run: user %d %+.0f ml at %s",
                 body.user_id, body.value_ml, body.timestamp or "now")
        return {
            "ok": True, "dry_run": True, "user_id": body.user_id,
            "value_ml": body.value_ml, "timestamp": body.timestamp,
        }

    client = authed(body.user_id)
    before = client.hydration_total_ml(
        body.cdate or (body.timestamp or "")[:10] or "")
    result = client.add_hydration(body.value_ml, body.timestamp, body.cdate)
    log.info("hydration: user %d %+.0f ml (was %.0f ml)",
             body.user_id, body.value_ml, before)
    return {
        "ok": True, "user_id": body.user_id, "value_ml": body.value_ml,
        "before_ml": before, "result": result,
    }


# The API enforces the same limit before forwarding.
MAX_UPLOAD_BYTES = 200 << 20


@app.post("/import")
async def import_file(file: UploadFile = File(...)) -> dict[str, Any]:
    """Import a .fit file, a Garmin CSV export, or a full export .zip.

    Needs no authentication — this is the path that keeps working when the API
    breaks, which is the whole reason it exists.
    """
    data = await file.read(MAX_UPLOAD_BYTES + 1)
    if len(data) > MAX_UPLOAD_BYTES:
        raise HTTPException(413, f"the file is larger than {MAX_UPLOAD_BYTES >> 20} MB")
    name = (file.filename or "").lower()

    if name.endswith(".zip"):
        try:
            result = importer.parse_archive(data)
        except importer.ArchiveTooLarge as e:
            raise HTTPException(413, str(e)) from e
        except zipfile.BadZipFile as e:
            raise HTTPException(400, "that is not a readable .zip file") from e
    elif name.endswith(".csv"):
        rows = importer.parse_csv(data)
        result = {"activities": rows, "csv_rows": len(rows), "fit_files": 0, "failed": 0}
    elif name.endswith(".fit"):
        found = importer.parse_fit(data)
        result = {
            "activities": found,
            "fit_files": 1 if found else 0, "csv_rows": 0,
            "failed": 0 if found else 1,
        }
    else:
        raise HTTPException(400, "expected a .fit, .csv, or .zip file")

    for a in result["activities"]:
        a["intensity"] = importer.infer_intensity(a)
        a.setdefault("garmin_activity_id", 0)

    if not result["activities"]:
        raise HTTPException(
            422,
            f"No activities found in {file.filename}. "
            "A Garmin export .zip, an activities CSV, or a .fit file are all accepted.",
        )

    log.info("imported %d activities from %s", len(result["activities"]), file.filename)
    return result


def _run_backfill(user_id: int, years: int) -> None:
    client = client_for(user_id)
    with _backfill_lock:
        _backfill_buffers[user_id] = []
    for a in client.backfill(years=years):
        with _backfill_lock:
            _backfill_buffers[user_id].append(a)


@app.post("/backfill")
def backfill(user_id: int, years: int = 3) -> dict[str, Any]:
    client = authed(user_id)
    # Per user, so one account's backfill does not block the other's.
    if client.state.running:
        raise HTTPException(409, f"backfill already running for user {user_id}")
    threading.Thread(target=_run_backfill, args=(user_id, years), daemon=True).start()
    return {"started": True, "years": years, "user_id": user_id}


@app.get("/backfill/drain")
def drain(user_id: int, max_items: int = 500) -> dict[str, Any]:
    """Hand over what has been fetched so far for one user, and clear it.

    Draining incrementally means a long backfill persists as it goes rather
    than risking everything on one final handover.
    """
    client = client_for(user_id)
    with _backfill_lock:
        buf = _backfill_buffers.get(user_id, [])
        batch = buf[:max_items]
        _backfill_buffers[user_id] = buf[max_items:]
        remaining = len(_backfill_buffers[user_id])
    return {
        "activities": batch,
        "remaining_buffered": remaining,
        "running": client.state.running,
        "fetched": client.state.fetched,
        "user_id": user_id,
    }


@app.get("/status")
def status(user_id: int) -> dict[str, Any]:
    s = client_for(user_id).state
    with _backfill_lock:
        buffered = len(_backfill_buffers.get(user_id, []))
    return {
        "user_id": user_id,
        "running": s.running, "fetched": s.fetched,
        "oldest_seen": s.oldest_seen, "buffered": buffered,
        "started_at": s.started_at, "finished_at": s.finished_at,
        "rate_limited": s.rate_limited, "error": s.error,
    }
