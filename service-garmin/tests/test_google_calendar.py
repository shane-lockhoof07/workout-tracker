"""Google Calendar: only their own busy times, and only our own calendar."""

from __future__ import annotations

import json
import sys
from pathlib import Path
from urllib.parse import parse_qs, unquote, urlparse

import pytest
import requests
from fastapi import HTTPException

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from app import google_calendar as g

START, END = "2026-12-21T00:00:00-07:00", "2027-02-15T00:00:00-07:00"


def reply(status, body=None):
    r = requests.Response()
    r.status_code = status
    r._content = json.dumps(body).encode() if body is not None else b""
    return r


class FakeGoogle:
    def __init__(self):
        self.calendars = {}  # id -> {event id: event}, cancelled ones included
        self.listed = [
            {"id": "me@example.com", "primary": True, "accessRole": "owner"},
            {"id": "family@group.calendar.google.com", "accessRole": "owner"},
            {"id": "partner@example.com", "accessRole": "owner"},
            {"id": "team@group.calendar.google.com", "accessRole": "reader"}]
        self.busy = {"me@example.com": [{"start": "2026-12-26T07:00:00Z", "end": "2026-12-28T07:00:00Z"}]}
        self.scope = " ".join(g.SCOPES)
        self.access, self.revoked, self.asked, self.writes = 0, False, [], 0

    def post(self, url, data, timeout):
        if url == g.REVOKE_URL:
            self.revoked = True
            return reply(200, {})
        if self.revoked and data["grant_type"] == "refresh_token":
            return reply(400, {"error": "invalid_grant"})
        self.access += 1
        out = {"access_token": f"a{self.access}", "expires_in": 3600, "scope": self.scope}
        if data["grant_type"] == "authorization_code":
            out["refresh_token"] = "r"
        return reply(200, out)

    def request(self, _session, method, url, timeout, headers, params=None, json=None):
        if headers["Authorization"] != f"Bearer a{self.access}":
            return reply(401, {})
        parts = [unquote(p) for p in urlparse(url).path.removeprefix("/calendar/v3/").split("/")]
        if parts == ["users", "me", "calendarList"]:
            return reply(200, {"items": self.listed + [
                {"id": c, "accessRole": "owner"} for c in self.calendars]})
        if parts == ["freeBusy"]:
            self.asked = [i["id"] for i in json["items"]]
            return reply(200, {"calendars": {i: {"busy": self.busy.get(i, [])} if self.busy.get(i) != "error"
                                             else {"errors": [{"reason": "internalError"}]} for i in self.asked}})
        if parts == ["calendars"]:
            cid = f"training{len(self.calendars)}@group.calendar.google.com"
            self.calendars[cid] = {}
            return reply(200, {"id": cid})
        events = self.calendars.get(parts[1])
        if events is None:
            return reply(404, {})
        if method == "GET":
            return reply(200, {"items": [e for e in events.values() if e["status"] != "cancelled"]})
        self.writes += 1
        if method == "POST":
            if json["id"] in events:
                return reply(409, {})
            events[json["id"]] = {"status": "confirmed", **json}
        elif method == "PUT":
            events[parts[3]] = {"id": parts[3], "status": "confirmed", **json}
        elif method == "DELETE":
            events[parts[3]]["status"] = "cancelled"
            return reply(204)
        return reply(200, {})

    def on(self, n=0):
        return {i: e["summary"] for i, e in list(self.calendars.values())[n].items() if e["status"] != "cancelled"}


@pytest.fixture
def google(monkeypatch, tmp_path):
    fake = FakeGoogle()
    monkeypatch.setattr(g.requests, "post", fake.post)
    monkeypatch.setattr(g.requests.Session, "request", lambda s, m, u, **kw: fake.request(s, m, u, **kw))
    monkeypatch.setattr(g, "STORE", str(tmp_path / "google"))
    for k, v in {"CLIENT_ID": "id", "CLIENT_SECRET": "hush", "CALLBACK_URL": "https://host.ts.net/cb"}.items():
        monkeypatch.setattr(g, k, v)
    g._states.clear()
    return fake


def connect(user_id=1):
    q = parse_qs(urlparse(g.start(user_id)["url"]).query)
    assert q["access_type"] == ["offline"] and "hush" not in str(q)
    return g.finish(g.FinishBody(code="c", state=q["state"][0]), user_id)


def run(ids=(), title="Run", hour=6, user_id=1):
    return g.sync(g.SyncBody(start=START, end=END, sessions=[
        g.Session(id=i, title=title, start=f"2026-12-22T{hour:02}:00:00-07:00",
                  end=f"2026-12-22T{hour + 1:02}:00:00-07:00") for i in ids]), user_id)


def test_nothing_happens_before_connecting(google):
    assert run([1]) == {"connected": False, "busy": [], "changed": 0}
    assert g.status(1) == {"configured": True, "connected": False, "signed_out": False, "host": "host.ts.net"}


def test_busy_times_come_from_their_own_calendars_only(google):
    connect()
    run([1])
    out = run([1])
    assert google.asked == ["me@example.com", "family@group.calendar.google.com"]
    assert out["busy"] == google.busy["me@example.com"]


def counted():
    return {c["id"]: c["counted"] for c in g.calendars(1)["calendars"]}


def test_they_choose_which_calendars_count(google):
    assert g.calendars(1) == {"calendars": []}  # not connected
    connect()
    run([1])
    assert counted() == {"me@example.com": True, "family@group.calendar.google.com": True,
                         "partner@example.com": False, "team@group.calendar.google.com": False}
    g.choose(g.CountedBody(counted={"family@group.calendar.google.com": False}), 1)
    g.choose(g.CountedBody(counted={"team@group.calendar.google.com": True}), 1)
    run([1])
    assert google.asked == ["me@example.com", "team@group.calendar.google.com"]
    # One added later is not left out for want of a choice.
    google.listed.append({"id": "new@group.calendar.google.com", "summary": "Trips", "accessRole": "owner"})
    assert counted()["new@group.calendar.google.com"]


def test_a_calendar_turned_off_stays_off_after_connecting_again(google):
    connect()
    g.choose(g.CountedBody(counted={"family@group.calendar.google.com": False}), 1)
    connect()  # as after Google signs them out
    assert not counted()["family@group.calendar.google.com"]
    g.disconnect(1)
    with pytest.raises(HTTPException):
        g.choose(g.CountedBody(counted={"me@example.com": False}), 1)
    google.revoked = False
    connect()
    assert not counted()["family@group.calendar.google.com"] and counted()["me@example.com"]


def test_with_no_calendar_counted_they_are_free(google):
    connect()
    g.choose(g.CountedBody(counted={c: False for c in counted()}), 1)
    assert run([1])["busy"] == [] and google.on() == {"session1": "Run"}


def test_a_calendar_that_cannot_be_read_is_not_taken_as_free(google):
    connect()
    google.busy["me@example.com"] = "error"
    with pytest.raises(HTTPException) as e:
        run()
    assert e.value.status_code == 502


def test_the_calendar_follows_the_plan(google):
    connect()
    assert run([1, 2])["changed"] == 2
    assert run([1, 2])["changed"] == 0  # nothing new, nothing written
    assert run([1, 2], hour=8)["changed"] == 2  # moved
    assert run([2], hour=8)["changed"] == 1
    assert google.on() == {"session2": "Run"}
    assert run([1, 2], hour=8)["changed"] == 1  # back in the plan, under its old id
    assert google.on() == {"session1": "Run", "session2": "Run"}
    assert len(google.calendars) == 1


def test_an_event_they_added_to_the_training_calendar_is_left_alone(google):
    connect()
    run([1])
    list(google.calendars.values())[0]["theirs"] = {"id": "theirs", "summary": "Massage", "status": "confirmed"}
    run([])
    assert google.on() == {"theirs": "Massage"}


def test_a_deleted_training_calendar_is_made_again(google):
    connect()
    run([1])
    gone = next(iter(google.calendars))
    google.calendars = {"x@group.calendar.google.com": {}}
    run([1])
    assert gone not in google.calendars and google.on(1) == {"session1": "Run"}


def test_connecting_again_uses_the_same_calendar(google):
    connect()
    run([1])
    g.disconnect(1)
    assert google.revoked and not g.status(1)["connected"]
    assert "r" not in g._load(1).values()
    google.revoked = False
    connect()
    run([1])
    assert len(google.calendars) == 1


def test_an_expired_access_token_is_renewed(google):
    connect()
    google.access += 1  # Google has moved on from the one we hold
    assert run([1])["connected"]


def test_a_withdrawn_sign_in_is_said_once_and_then_left(google):
    connect()
    google.revoked = True
    google.access += 1
    with pytest.raises(HTTPException) as e:
        run()
    assert e.value.status_code == 401 and g.status(1)["signed_out"]
    assert run()["connected"] is False
    google.revoked = False
    connect()
    assert not g.status(1)["signed_out"] and run()["connected"]


def test_a_permission_left_unticked_is_refused(google):
    google.scope = g.SCOPES[0]
    with pytest.raises(HTTPException) as e:
        connect()
    assert "tick every box" in e.value.detail and not g.status(1)["connected"]


def test_nobody_can_finish_someone_elses_sign_in(google):
    state = parse_qs(urlparse(g.start(1)["url"]).query)["state"][0]
    with pytest.raises(HTTPException):
        g.finish(g.FinishBody(code="c", state=state), 2)
    assert not g.status(1)["connected"] and not g.status(2)["connected"]
