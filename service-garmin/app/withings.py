"""Body weight from Withings scales.

It lives here because this is the service that may reach the internet and
already keeps each person's sign-ins on the token volume. The client secret and
the tokens never reach the main application.

Connecting is OAuth: `start` gives the address of Withings' consent page,
Withings sends the browser back to the app with a code, and `finish` trades the
code for tokens. An access token lasts three hours. Refreshing it also replaces
the refresh token, so the new pair is on disk before it is used.
"""

from __future__ import annotations

import json
import logging
import os
import secrets
import threading
import time
from datetime import datetime, timezone
from typing import Any
from urllib.parse import urlencode
from zoneinfo import ZoneInfo

import requests
from fastapi import APIRouter, HTTPException
from pydantic import BaseModel

from .client import TOKEN_ROOT

log = logging.getLogger(__name__)
router = APIRouter(prefix="/withings")

AUTHORIZE_URL = "https://account.withings.com/oauth2_user/authorize2"
API_URL = "https://wbsapi.withings.net"

CLIENT_ID = os.getenv("WITHINGS_CLIENT_ID", "").strip()
CLIENT_SECRET = os.getenv("WITHINGS_CLIENT_SECRET", "").strip()
# Exactly as registered with Withings.
CALLBACK_URL = os.getenv("WITHINGS_CALLBACK_URL", "").strip()

# Not inside a user's Garmin directory, which disconnecting Garmin deletes.
STORE = os.path.join(TOKEN_ROOT, "withings")

WEIGHT, FAT_PERCENT = 1, 6
# Who a reading belongs to: 0 and 8 the scale knew the person, 2 typed in, 7
# confirmed. 1 means the scale was unsure which household member it was.
OURS = {0, 2, 7, 8}

# Answers that mean the sign-in no longer works, rather than "try later".
SIGNED_OUT = {100, 101, 102, 200, 401, 503}

STATE_TTL_S = 15 * 60
_states: dict[str, tuple[int, float]] = {}
_lock = threading.Lock()


class WithingsError(Exception):
    def __init__(self, status: int, detail: str = ""):
        super().__init__(f"Withings answered {status} {detail}".strip())
        self.status = status


def configured() -> bool:
    return bool(CLIENT_ID and CLIENT_SECRET and CALLBACK_URL)


def _path(user_id: int) -> str:
    return os.path.join(STORE, f"user-{int(user_id)}.json")


def _load(user_id: int) -> dict[str, Any] | None:
    try:
        with open(_path(user_id)) as fh:
            return json.load(fh)
    except FileNotFoundError:
        return None


def _save(user_id: int, tokens: dict[str, Any]) -> None:
    """Write atomically: half a token file would mean signing in again."""
    os.makedirs(STORE, mode=0o700, exist_ok=True)
    tmp = _path(user_id) + ".tmp"
    fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w") as fh:
        json.dump(tokens, fh)
        fh.flush()
        os.fsync(fh.fileno())
    os.replace(tmp, _path(user_id))


def _post(path: str, data: dict[str, Any], access_token: str = "") -> dict[str, Any]:
    headers = {"Authorization": f"Bearer {access_token}"} if access_token else {}
    r = requests.post(API_URL + path, data=data, headers=headers, timeout=30)
    r.raise_for_status()
    out = r.json()
    # Withings reports errors in the body of a 200.
    if out.get("status") != 0:
        raise WithingsError(int(out.get("status", -1)), str(out.get("error", "")))
    return out.get("body") or {}


def _request_token(user_id: int, **grant: str) -> dict[str, Any]:
    body = _post("/v2/oauth2", {
        "action": "requesttoken", "client_id": CLIENT_ID, "client_secret": CLIENT_SECRET, **grant})
    tokens = {
        "access_token": body["access_token"], "refresh_token": body["refresh_token"],
        "expires_at": time.time() + int(body.get("expires_in", 10800)),
    }
    _save(user_id, tokens)
    return tokens


def _fresh(user_id: int, tokens: dict[str, Any], force: bool = False) -> dict[str, Any]:
    if not force and tokens["expires_at"] > time.time() + 120:
        return tokens
    return _request_token(user_id, grant_type="refresh_token", refresh_token=tokens["refresh_token"])


def _measures(access_token: str, days: int) -> tuple[list[dict[str, Any]], str]:
    now = int(time.time())
    groups: list[dict[str, Any]] = []
    tz, offset = "UTC", 0
    while True:
        body = _post("/measure", {
            "action": "getmeas", "meastypes": f"{WEIGHT},{FAT_PERCENT}", "category": 1,
            "startdate": now - days * 86400, "enddate": now, "offset": offset}, access_token)
        groups += body.get("measuregrps") or []
        tz = body.get("timezone") or tz
        following = body.get("offset") or 0
        if not body.get("more") or following <= offset:
            return groups, tz
        offset = following


def daily_weights(groups: list[dict[str, Any]], tz: str) -> list[dict[str, Any]]:
    """One row a day, from the first weigh-in: morning weight compares best."""
    try:
        zone: Any = ZoneInfo(tz)
    except Exception:  # an unknown zone, or no zone data in the image
        zone = None if tz != "UTC" else timezone.utc
    days: dict[str, dict[str, Any]] = {}
    for g in sorted(groups, key=lambda g: g["date"]):
        if g.get("attrib") not in OURS:
            continue
        # value 72345, unit -3 is 72.345
        got = {m["type"]: m["value"] * 10 ** m["unit"] for m in g.get("measures", [])}
        if not 20 < got.get(WEIGHT, 0) < 400:
            continue
        when = datetime.fromtimestamp(g["date"], tz=timezone.utc).astimezone(zone)
        row = {"date": when.strftime("%Y-%m-%d"), "weight_kg": round(got[WEIGHT], 3)}
        if 0 < got.get(FAT_PERCENT, 0) < 100:
            row["body_fat_pct"] = round(got[FAT_PERCENT], 1)
        days.setdefault(row["date"], row)
    return list(days.values())


def _need_config() -> None:
    if not configured():
        raise HTTPException(400, "Withings is not set up on the server")


def _unavailable(e: Exception) -> HTTPException:
    log.warning("withings: %s", e)
    return HTTPException(502, "Withings is not answering. Try again later.")


class FinishBody(BaseModel):
    code: str
    state: str


@router.get("/status")
def status(user_id: int) -> dict[str, Any]:
    tokens = _load(user_id) if configured() else None
    return {"configured": configured(), "connected": tokens is not None,
            "signed_out": bool(tokens and tokens.get("signed_out"))}


@router.post("/start")
def start(user_id: int) -> dict[str, Any]:
    _need_config()
    state = secrets.token_urlsafe(24)
    now = time.time()
    with _lock:
        for s in [s for s, (_, until) in _states.items() if until < now]:
            del _states[s]
        _states[state] = (user_id, now + STATE_TTL_S)
    return {"url": AUTHORIZE_URL + "?" + urlencode({
        "response_type": "code", "client_id": CLIENT_ID, "scope": "user.metrics",
        "redirect_uri": CALLBACK_URL, "state": state})}


@router.post("/finish")
def finish(body: FinishBody, user_id: int) -> dict[str, Any]:
    _need_config()
    with _lock:
        # Once, and only for whoever started it: nobody can attach their scale
        # to another account.
        owner, until = _states.pop(body.state, (None, 0.0))
        if owner != user_id or until < time.time():
            raise HTTPException(400, "That sign-in has expired. Connect again.")
        try:
            _request_token(user_id, grant_type="authorization_code", code=body.code,
                           redirect_uri=CALLBACK_URL)
        except WithingsError as e:
            log.warning("withings: connecting user %d: %s", user_id, e)
            raise HTTPException(400, f"Withings refused the sign-in (code {e.status}). Connect again.") from e
        except requests.RequestException as e:
            raise _unavailable(e) from e
    log.info("user %d connected Withings", user_id)
    return {"connected": True}


@router.post("/disconnect")
def disconnect(user_id: int) -> dict[str, Any]:
    with _lock:
        try:
            os.remove(_path(user_id))
        except FileNotFoundError:
            pass
    return {"connected": False}


@router.get("/weights")
def weights(user_id: int, days: int = 30) -> dict[str, Any]:
    _need_config()
    # One at a time: two refreshes at once would invalidate each other's token.
    with _lock:
        tokens = _load(user_id)
        if tokens is None:
            return {"connected": False, "metrics": []}
        try:
            fresh = _fresh(user_id, tokens)
            try:
                groups, tz = _measures(fresh["access_token"], days)
            except WithingsError as e:
                if e.status != 401:
                    raise
                fresh = _fresh(user_id, fresh, force=True)
                groups, tz = _measures(fresh["access_token"], days)
        except WithingsError as e:
            if e.status not in SIGNED_OUT:
                raise _unavailable(e) from e
            log.warning("withings: user %d: %s", user_id, e)
            # The latest pair, which a refresh may just have replaced.
            _save(user_id, {**(_load(user_id) or tokens), "signed_out": True})
            raise HTTPException(401, "Withings has signed you out. Connect it again under Account.") from e
        except requests.RequestException as e:
            raise _unavailable(e) from e
        if fresh.get("signed_out"):
            _save(user_id, {k: v for k, v in fresh.items() if k != "signed_out"})
    return {"connected": True, "metrics": daily_weights(groups, tz)}
