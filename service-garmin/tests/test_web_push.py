"""Web Push: the API's headers go out, and the push service's answer comes back."""

import sys
from pathlib import Path
from types import SimpleNamespace

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from app import web_push as w


def test_the_push_services_answer_is_returned(monkeypatch):
    sent = {}
    monkeypatch.setattr(w.requests, "post", lambda url, **kw: sent.update(kw, url=url) or SimpleNamespace(status_code=410))
    assert w.send(w.Push(endpoint="https://web.push.apple.com/x", headers={"TTL": "60"})) == {"status": 410}
    assert sent == {"url": "https://web.push.apple.com/x", "headers": {"TTL": "60"}, "timeout": 30, "allow_redirects": False}
