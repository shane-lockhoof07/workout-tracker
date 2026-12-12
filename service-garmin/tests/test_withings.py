"""Withings: whose weight it is, and keeping the sign-in alive."""

from __future__ import annotations

import json
import sys
from pathlib import Path
from urllib.parse import parse_qs, urlparse

import pytest
import requests
from fastapi import HTTPException

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from app import withings as w

MORNING = 1765458000  # 2025-12-11 06:00 in Denver


def group(date, kg, attrib=0, fat=None):
    measures = [{"type": 1, "value": int(kg * 1000), "unit": -3}]
    if fat:
        measures.append({"type": 6, "value": int(fat * 100), "unit": -2})
    return {"date": date, "attrib": attrib, "measures": measures}


class FakeWithings:
    """Withings' token and measure calls, with rotating refresh tokens."""

    def __init__(self):
        self.n = 0
        self.valid = None
        self.calls = []
        self.fail = {}  # path -> status to answer

    def post(self, url, data, headers, timeout):
        path = url.removeprefix(w.API_URL)
        self.calls.append((path, data))
        reply = requests.Response()
        reply.status_code = 200
        reply._content = json.dumps(self.answer(path, data, headers)).encode()
        return reply

    def answer(self, path, data, headers):
        if path in self.fail:
            return {"status": self.fail[path], "error": "no"}
        if path == "/v2/oauth2":
            if data["grant_type"] == "refresh_token" and data["refresh_token"] != f"refresh-{self.n}":
                return {"status": 503, "error": "Invalid Params"}
            self.n += 1
            self.valid = f"access-{self.n}"
            return {"status": 0, "body": {"access_token": self.valid, "refresh_token": f"refresh-{self.n}",
                                          "expires_in": 10800}}
        if headers.get("Authorization") != f"Bearer {self.valid}":
            return {"status": 401, "error": "invalid_token"}
        return {"status": 0, "body": {"timezone": "America/Denver", "measuregrps": [group(MORNING, 80.5)]}}


@pytest.fixture
def api(monkeypatch, tmp_path):
    fake = FakeWithings()
    monkeypatch.setattr(w.requests, "post", fake.post)
    monkeypatch.setattr(w, "STORE", str(tmp_path / "withings"))
    for k, v in {"CLIENT_ID": "id", "CLIENT_SECRET": "hush", "CALLBACK_URL": "https://host/cb"}.items():
        monkeypatch.setattr(w, k, v)
    w._states.clear()
    return fake


def connect(user_id=1):
    q = parse_qs(urlparse(w.start(user_id)["url"]).query)
    assert q["redirect_uri"] == ["https://host/cb"] and q["scope"] == ["user.metrics"]
    assert "hush" not in str(q)
    return w.finish(w.FinishBody(code="c", state=q["state"][0]), user_id)


def test_connect_then_read(api):
    assert w.weights(1) == {"connected": False, "metrics": []}
    connect()
    assert [m["weight_kg"] for m in w.weights(1)["metrics"]] == [80.5]
    assert w.status(1)["connected"] and not w.status(2)["connected"]
    w.disconnect(1)
    assert not w.status(1)["connected"]


def test_a_sign_in_belongs_to_who_started_it_and_works_once(api):
    state = parse_qs(urlparse(w.start(1)["url"]).query)["state"][0]
    with pytest.raises(HTTPException):
        w.finish(w.FinishBody(code="c", state=state), 2)
    with pytest.raises(HTTPException):  # and it is spent
        w.finish(w.FinishBody(code="c", state=state), 1)
    assert not api.calls


def test_the_replaced_refresh_token_is_kept(api):
    connect()
    for _ in range(3):  # each refresh needs the token the last one returned
        t = w._load(1)
        t["expires_at"] = 0
        w._save(1, t)
        w.weights(1)
    assert w._load(1)["refresh_token"] == "refresh-4"


def test_a_rejected_access_token_is_refreshed_once(api):
    connect()
    api.valid = "something-else"
    assert w.weights(1)["metrics"]


def test_signed_out_says_so_and_an_outage_does_not(api):
    connect()
    api.fail["/measure"] = 601  # too many requests
    with pytest.raises(HTTPException) as e:
        w.weights(1)
    assert e.value.status_code == 502 and not w.status(1)["signed_out"]
    api.fail = {"/measure": 401, "/v2/oauth2": 503}
    with pytest.raises(HTTPException) as e:
        w.weights(1)
    assert e.value.status_code == 401 and w.status(1)["signed_out"]
    api.fail = {}
    connect()
    assert not w.status(1)["signed_out"]


def test_one_weight_a_day_and_only_your_own():
    hour = 3600
    rows = w.daily_weights([
        group(MORNING + 14 * hour, 82.0),             # that evening
        group(MORNING, 80.5, fat=15.2),
        group(MORNING - 1 * hour, 61.0, attrib=1),    # the scale was not sure who
        group(MORNING + 24 * hour, 6.0, attrib=2),    # the cat
    ], "America/Denver")
    assert rows == [{"date": "2025-12-11", "weight_kg": 80.5, "body_fat_pct": 15.2}]


def test_not_set_up(monkeypatch):
    monkeypatch.setattr(w, "CLIENT_SECRET", "")
    assert w.status(1) == {"configured": False, "connected": False, "signed_out": False}
    with pytest.raises(HTTPException):
        w.start(1)
