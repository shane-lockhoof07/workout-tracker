"""Google Calendar: when someone is busy, and their workouts on a calendar.

It lives here for the reasons withings.py does: this service may reach the
internet and keeps each person's sign-ins, and the client secret and the tokens
never reach the main application.

The access asked for is the least that works. Busy times come from Google's
free/busy answer, which has no titles or details and leaves out anything marked
Free. Workouts go on a calendar this app makes, and the access to write covers
only calendars it made. The app is in charge of that calendar: an event moved or
deleted there is put back by the next sync.
"""

from __future__ import annotations

import json
import logging
import os
import secrets
import threading
import time
from collections.abc import Iterator
from contextlib import contextmanager
from datetime import datetime
from typing import Any
from urllib.parse import quote, urlencode, urlsplit

import requests
from fastapi import APIRouter, HTTPException
from pydantic import BaseModel

from .client import TOKEN_ROOT

log = logging.getLogger(__name__)
router = APIRouter(prefix="/google")

AUTHORIZE_URL = "https://accounts.google.com/o/oauth2/v2/auth"
TOKEN_URL = "https://oauth2.googleapis.com/token"
REVOKE_URL = "https://oauth2.googleapis.com/revoke"
API_URL = "https://www.googleapis.com/calendar/v3"

SCOPES = [
    "https://www.googleapis.com/auth/calendar.freebusy",
    "https://www.googleapis.com/auth/calendar.calendarlist.readonly",
    "https://www.googleapis.com/auth/calendar.app.created",
]

CLIENT_ID = os.getenv("GOOGLE_CLIENT_ID", "").strip()
CLIENT_SECRET = os.getenv("GOOGLE_CLIENT_SECRET", "").strip()
# Exactly as registered with Google.
CALLBACK_URL = os.getenv("GOOGLE_CALLBACK_URL", "").strip()

# Not inside a user's Garmin directory, which disconnecting Garmin deletes.
STORE = os.path.join(TOKEN_ROOT, "google")

CALENDAR_NAME = "Training"
# What outlives a sign-in: connecting again makes no second calendar, and does
# not go back to counting one they turned off.
LASTING = ("calendar_id", "counted")
# Google lets the writer choose an event's id, from a-v and 0-9. Made from the
# session's id, so the same session is always the same event.
EVENT_PREFIX = "session"

STATE_TTL_S = 15 * 60
_states: dict[str, tuple[int, float]] = {}
_lock = threading.Lock()


class SignedOut(Exception):
    """Google no longer accepts the sign-in: only connecting again helps."""


class GoogleError(Exception):
    def __init__(self, status: int, reason: str = ""):
        super().__init__(f"Google answered {status} {reason}".strip())
        self.status = status


def configured() -> bool:
    return bool(CLIENT_ID and CLIENT_SECRET and CALLBACK_URL)


def _path(user_id: int) -> str:
    return os.path.join(STORE, f"user-{int(user_id)}.json")


def _load(user_id: int) -> dict[str, Any]:
    """What is kept for someone. Disconnected, that is only what LASTING names."""
    try:
        with open(_path(user_id)) as fh:
            return json.load(fh)
    except FileNotFoundError:
        return {}


def _save(user_id: int, kept: dict[str, Any]) -> None:
    """Write atomically: half a token file would mean signing in again."""
    os.makedirs(STORE, mode=0o700, exist_ok=True)
    tmp = _path(user_id) + ".tmp"
    fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w") as fh:
        json.dump(kept, fh)
        fh.flush()
        os.fsync(fh.fileno())
    os.replace(tmp, _path(user_id))


def _token(**grant: str) -> dict[str, Any]:
    r = requests.post(TOKEN_URL, timeout=30, data={
        "client_id": CLIENT_ID, "client_secret": CLIENT_SECRET, **grant})
    if r.status_code != 200:
        try:
            reason = str(r.json().get("error", ""))
        except ValueError:
            reason = ""
        if reason == "invalid_grant":
            raise SignedOut(reason)
        raise GoogleError(r.status_code, reason)
    return r.json()


class _Calendar:
    """One person's calls to the Calendar API."""

    def __init__(self, user_id: int, kept: dict[str, Any]):
        self.user_id, self.kept = user_id, kept
        self.http = requests.Session()

    def _refresh(self) -> None:
        got = _token(grant_type="refresh_token", refresh_token=self.kept["refresh_token"])
        self.kept.update(access_token=got["access_token"],
                         expires_at=time.time() + int(got.get("expires_in", 3600)))
        if got.get("refresh_token"):
            self.kept["refresh_token"] = got["refresh_token"]
        _save(self.user_id, self.kept)

    def call(self, method: str, path: str, **kw: Any) -> dict[str, Any]:
        if self.kept.get("expires_at", 0) < time.time() + 120:
            self._refresh()
        for again in (True, False):
            r = self.http.request(method, API_URL + path, timeout=30, headers={
                "Authorization": f"Bearer {self.kept['access_token']}"}, **kw)
            if r.status_code != 401 or not again:
                break
            self._refresh()
        if r.status_code >= 400:
            raise GoogleError(r.status_code, r.reason or "")
        return r.json() if r.content else {}

    def pages(self, path: str, **params: Any) -> list[dict[str, Any]]:
        items: list[dict[str, Any]] = []
        while True:
            page = self.call("GET", path, params=params)
            items += page.get("items") or []
            if not page.get("nextPageToken"):
                return items
            params["pageToken"] = page["nextPageToken"]

    def calendars(self) -> list[dict[str, Any]]:
        """Their calendars, and whether each one's busy times count.

        Until they say otherwise, those that are their own do. Someone else's
        calendar shared with them is not their time, even with full rights to
        it, which couples often give each other. A person's main calendar is
        named by their address, so another person's is told apart from one both
        use by its id. An extra calendar someone shared with full rights looks
        like their own, which is why they can choose.
        """
        chosen = self.kept.get("counted") or {}
        out = []
        for c in self.pages("/users/me/calendarList", maxResults=250):
            if c["id"] == self.kept.get("calendar_id"):
                continue
            main = bool(c.get("primary"))
            own = main or (c.get("accessRole") == "owner"
                           and c["id"].endswith("@group.calendar.google.com"))
            out.append({"id": c["id"], "name": c.get("summaryOverride") or c.get("summary") or c["id"],
                        "main": main, "counted": bool(chosen.get(c["id"], own))})
        return sorted(out, key=lambda c: (not c["main"], c["name"].lower()))

    def busy(self, start: str, end: str) -> list[dict[str, str]]:
        """When they are busy, on the calendars that count."""
        ids = [c["id"] for c in self.calendars() if c["counted"]]
        out: list[dict[str, str]] = []
        for i in range(0, len(ids), 50):  # the most Google takes at once
            got = self.call("POST", "/freeBusy", json={
                "timeMin": start, "timeMax": end, "items": [{"id": c} for c in ids[i:i + 50]]})
            for cal in (got.get("calendars") or {}).values():
                if cal.get("errors"):
                    # Read as free, a trip would be planned over.
                    raise GoogleError(502, str(cal["errors"][0].get("reason", "")))
                out += [{"start": b["start"], "end": b["end"]} for b in cal.get("busy") or []]
        return out

    def _make_calendar(self) -> None:
        made = self.call("POST", "/calendars", json={"summary": CALENDAR_NAME})
        self.kept["calendar_id"] = made["id"]
        _save(self.user_id, self.kept)

    def write(self, start: str, end: str, sessions: list[Session]) -> int:
        """Make the calendar between two times hold exactly these sessions."""
        if not self.kept.get("calendar_id"):
            self._make_calendar()
        query = {"timeMin": start, "timeMax": end, "maxResults": 2500}
        try:
            there = self.pages(self._events(), **query)
        except GoogleError as e:
            if e.status not in (404, 410):
                raise
            self._make_calendar()  # they deleted it
            there = []
        current = {e["id"]: e for e in there if str(e.get("id", "")).startswith(EVENT_PREFIX)}
        changed = 0
        for s in sessions:
            event_id = f"{EVENT_PREFIX}{s.id}"
            old = current.pop(event_id, None)
            if old and old.get("summary") == s.title and _same_times(old, s):
                continue
            body = {"summary": s.title, "start": {"dateTime": s.start}, "end": {"dateTime": s.end}}
            if old:
                self.call("PUT", self._events(event_id), json=body)
            else:
                try:
                    self.call("POST", self._events(), json={"id": event_id, **body})
                except GoogleError as e:
                    if e.status != 409:
                        raise
                    # An id is never free again: it was deleted, or it sits
                    # outside these dates. Writing over it brings it back.
                    self.call("PUT", self._events(event_id), json={**body, "status": "confirmed"})
            changed += 1
        for event_id in current:
            try:
                self.call("DELETE", self._events(event_id))
            except GoogleError as e:
                if e.status not in (404, 410):  # gone already
                    raise
            changed += 1
        return changed

    def _events(self, event_id: str = "") -> str:
        path = f"/calendars/{quote(self.kept['calendar_id'], safe='')}/events"
        return f"{path}/{event_id}" if event_id else path


def _same_times(event: dict[str, Any], s: Session) -> bool:
    """Google may answer in another zone, so the instants are compared."""
    try:
        return all(datetime.fromisoformat(event[k]["dateTime"]) == datetime.fromisoformat(v)
                   for k, v in (("start", s.start), ("end", s.end)))
    except (KeyError, TypeError, ValueError):
        return False


def _need_config() -> None:
    if not configured():
        raise HTTPException(400, "Google Calendar is not set up on the server")


def _unavailable(e: Exception) -> HTTPException:
    log.warning("google calendar: %s", e)
    return HTTPException(502, "Google Calendar is not answering. Try again later.")


@contextmanager
def _asking(user_id: int, kept: dict[str, Any]) -> Iterator[_Calendar]:
    """Calls to Google for one person, with what goes wrong put in words."""
    try:
        yield _Calendar(user_id, kept)
    except SignedOut as e:
        log.warning("google calendar: user %d is signed out", user_id)
        _save(user_id, {**kept, "signed_out": True})
        raise HTTPException(401, "Google has signed you out. Connect it again under Account.") from e
    except (GoogleError, requests.RequestException) as e:
        raise _unavailable(e) from e


class FinishBody(BaseModel):
    code: str
    state: str


class Session(BaseModel):
    id: int
    title: str
    start: str
    end: str


class CountedBody(BaseModel):
    counted: dict[str, bool]


class SyncBody(BaseModel):
    start: str
    end: str
    sessions: list[Session]


@router.get("/status")
def status(user_id: int) -> dict[str, Any]:
    kept = _load(user_id) if configured() else {}
    return {"configured": configured(), "connected": "refresh_token" in kept,
            "signed_out": bool(kept.get("signed_out")),
            # Google sends the browser here, so they have to be signed in here.
            "host": urlsplit(CALLBACK_URL).netloc}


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
        "response_type": "code", "client_id": CLIENT_ID, "scope": " ".join(SCOPES),
        "redirect_uri": CALLBACK_URL, "state": state,
        # Without both, Google gives a refresh token only the first time ever.
        "access_type": "offline", "prompt": "consent"})}


@router.post("/finish")
def finish(body: FinishBody, user_id: int) -> dict[str, Any]:
    _need_config()
    with _lock:
        # Once, and only for whoever started it: nobody can attach their
        # calendar to another account.
        owner, until = _states.pop(body.state, (None, 0.0))
        if owner != user_id or until < time.time():
            raise HTTPException(400, "That sign-in has expired. Connect again.")
        try:
            got = _token(grant_type="authorization_code", code=body.code, redirect_uri=CALLBACK_URL)
        except (SignedOut, GoogleError) as e:
            log.warning("google calendar: connecting user %d: %s", user_id, e)
            raise HTTPException(400, "Google refused the sign-in. Connect again.") from e
        except requests.RequestException as e:
            raise _unavailable(e) from e
        # Google's page has a tick box for each permission.
        if set(SCOPES) - set(str(got.get("scope", "")).split()):
            raise HTTPException(400, "Google did not give all three permissions. "
                                     "Connect again and tick every box.")
        if not got.get("refresh_token"):
            raise HTTPException(400, "Google gave a sign-in that would not last. Connect again.")
        kept = {k: v for k, v in _load(user_id).items() if k in LASTING}
        _save(user_id, {**kept, "access_token": got["access_token"], "refresh_token": got["refresh_token"],
                        "expires_at": time.time() + int(got.get("expires_in", 3600))})
    log.info("user %d connected Google Calendar", user_id)
    return {"connected": True}


@router.post("/disconnect")
def disconnect(user_id: int) -> dict[str, Any]:
    with _lock:
        kept = _load(user_id)
        if kept.get("refresh_token"):
            _save(user_id, {k: v for k, v in kept.items() if k in LASTING})
            try:
                requests.post(REVOKE_URL, data={"token": kept["refresh_token"]}, timeout=30)
            except requests.RequestException as e:
                log.warning("google calendar: could not tell Google that user %d left: %s", user_id, e)
    return {"connected": False}


@router.post("/sync")
def sync(body: SyncBody, user_id: int) -> dict[str, Any]:
    with _lock:
        kept = _load(user_id) if configured() else {}
        # Asked every quarter of an hour for everyone, so having nothing to do
        # is an ordinary answer.
        if "refresh_token" not in kept or kept.get("signed_out"):
            return {"connected": False, "busy": [], "changed": 0}
        with _asking(user_id, kept) as cal:
            return {"connected": True, "busy": cal.busy(body.start, body.end),
                    "changed": cal.write(body.start, body.end, body.sessions)}


@router.get("/calendars")
def calendars(user_id: int) -> dict[str, Any]:
    with _lock:
        kept = _load(user_id) if configured() else {}
        if "refresh_token" not in kept or kept.get("signed_out"):
            return {"calendars": []}
        with _asking(user_id, kept) as cal:
            return {"calendars": cal.calendars()}


@router.post("/calendars")
def choose(body: CountedBody, user_id: int) -> dict[str, Any]:
    """Keep what they changed. A calendar not named here follows the rule in
    calendars(), so one they add later does too."""
    with _lock:
        kept = _load(user_id)
        if "refresh_token" not in kept:
            raise HTTPException(400, "Google Calendar is not connected")
        _save(user_id, {**kept, "counted": {**(kept.get("counted") or {}), **body.counted}})
    return {"saved": True}
