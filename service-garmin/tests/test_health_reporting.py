"""What /health reports about connections.

The bug these exist for: resume() caches its result in c.api, so a client that
failed because no token existed yet stayed failed for the life of the process.
A user who connected *after* the pod started was reported as disconnected —
while asking about that same user directly said connected. The contradiction
made a working reconnect look like a persistence failure, and cost a full
diagnostic round-trip on the Pi.
"""

from __future__ import annotations

import sys
from pathlib import Path
from unittest.mock import MagicMock

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from app import main as M


def fresh_service(tmp_path, monkeypatch):
    """A service with an empty client registry pointed at tmp_path."""
    monkeypatch.setattr(M, "TOKEN_ROOT", str(tmp_path))
    monkeypatch.setattr("app.client.TOKEN_ROOT", str(tmp_path), raising=False)
    M._clients.clear()
    return M


def connected_client(uid, tmp_path):
    """A client whose token loads."""
    c = M.client_for(uid)
    c.token_dir = str(tmp_path / f"user-{uid}")
    Path(c.token_dir).mkdir(parents=True, exist_ok=True)
    (Path(c.token_dir) / "garmin_tokens.json").write_text("{}")
    api = MagicMock()
    api.display_name = f"uuid-{uid}"
    api.full_name = f"User {uid}"
    c.api = api
    c.username = api.display_name
    return c


def test_connecting_after_startup_is_reported(tmp_path, monkeypatch):
    """The Pi's exact sequence: pod starts, then a user connects.

    The token must arrive on disk *without* anyone setting c.api — that is
    what a login in another process, or a resume that can now succeed, looks
    like. Setting c.api directly would bypass the cached failure this guards.
    """
    svc = fresh_service(tmp_path, monkeypatch)

    # User 2 has no token when the pod starts, so resume() fails and the
    # failure is cached in c.api = None.
    c2 = svc.client_for(2)
    c2.token_dir = str(tmp_path / "user-2")
    Path(c2.token_dir).mkdir(parents=True)

    # resume() succeeds only once a token file exists — like the real library.
    def resume_if_token_present():
        if c2.api is not None:
            return True
        if Path(c2.token_dir).exists() and any(Path(c2.token_dir).iterdir()):
            api = MagicMock()
            api.display_name = "uuid-2"
            c2.api = api
            c2.username = "uuid-2"
            return True
        return False

    c2.resume = resume_if_token_present  # type: ignore[method-assign]

    assert svc.health()["connected_users"] == [], "nothing on disk yet"

    # The reconnect: a token appears, and nothing touches the cached client.
    (Path(c2.token_dir) / "garmin_tokens.json").write_text("{}")

    out = svc.health()
    assert out["connected_users"] == [2], \
        "a user who connected after startup was not reported"
    assert "stale_token_users" not in out, \
        "a connected user must not be reported as having a stale token"


def test_per_user_and_summary_agree(tmp_path, monkeypatch):
    """The contradiction that made this so confusing must not be possible."""
    svc = fresh_service(tmp_path, monkeypatch)
    connected_client(2, tmp_path)

    summary = svc.health()
    per_user = svc.health(user_id=2)

    assert per_user["authenticated"] is True
    assert 2 in summary["connected_users"], \
        "per-user says connected while the summary says otherwise"


def test_a_token_that_will_not_load_is_named(tmp_path, monkeypatch):
    """Tokens on disk with nobody connected must not read as 'no tokens'."""
    svc = fresh_service(tmp_path, monkeypatch)

    c = svc.client_for(2)
    c.token_dir = str(tmp_path / "user-2")
    Path(c.token_dir).mkdir(parents=True)
    (Path(c.token_dir) / "garmin_tokens.json").write_text("{}")
    # resume() cannot make a session out of it.
    c.resume = lambda: False  # type: ignore[method-assign]

    out = svc.health()
    assert out["connected_users"] == []
    assert out.get("stale_token_users") == [2]
    assert "warning" in out
