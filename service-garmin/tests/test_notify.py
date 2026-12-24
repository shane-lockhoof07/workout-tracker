"""ntfy: the message goes out with the topic in the body, and the answer comes back."""

import sys
from pathlib import Path
from types import SimpleNamespace

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

import pytest

from app import notify as n


def test_the_topic_goes_in_the_body_and_the_answer_comes_back(monkeypatch):
    sent = {}
    monkeypatch.setattr(n.requests, "post", lambda url, **kw: sent.update(kw, url=url) or SimpleNamespace(status_code=429))
    got = n.send(n.Notification(server="https://ntfy.sh", topic="wkt-x", title="T", message="M", click="https://host/r"))
    assert got == {"status": 429}
    assert sent["url"] == "https://ntfy.sh"
    assert sent["json"] == {"topic": "wkt-x", "title": "T", "message": "M", "click": "https://host/r"}


def test_a_server_that_is_down_is_said_without_the_topic(monkeypatch):
    def down(*_, **__):
        raise n.requests.ConnectionError("wkt-x")

    monkeypatch.setattr(n.requests, "post", down)
    with pytest.raises(n.HTTPException) as e:
        n.send(n.Notification(server="https://ntfy.sh", topic="wkt-x", title="T", message="M"))
    assert e.value.status_code == 502 and "wkt-x" not in str(e.value.detail)
