"""Per-user session isolation.

The failure this guards against is silent: with one shared client, the second
user to log in overwrites the first's token, and every later sync returns the
second account's activities for both users. Nothing errors — the data is just
attributed to the wrong person.
"""

from __future__ import annotations

import sys
from pathlib import Path
from unittest.mock import MagicMock

import pytest

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from app import main
from app.client import GarminClient, token_dir_for


@pytest.fixture(autouse=True)
def clean_registry():
    """Each test starts with no sessions."""
    main._clients.clear()
    main._backfill_buffers.clear()
    yield
    main._clients.clear()
    main._backfill_buffers.clear()


def fake_session(user_id: int, name: str) -> GarminClient:
    c = GarminClient(user_id=user_id)
    api = MagicMock()
    api.display_name = name
    c.api = api
    c.username = name
    return c


def test_token_dirs_are_separate():
    assert token_dir_for(1) != token_dir_for(2)
    assert token_dir_for(1).endswith("user-1")
    assert token_dir_for(2).endswith("user-2")


def test_client_for_is_stable_per_user():
    a = main.client_for(1)
    b = main.client_for(1)
    c = main.client_for(2)
    assert a is b, "the same user must reuse one session"
    assert a is not c, "different users must not share a session"
    assert a.token_dir != c.token_dir


def test_one_login_does_not_authenticate_the_other():
    main._clients[1] = fake_session(1, "jordan_garmin")
    # User 2 has never logged in, so resuming must fail rather than inheriting
    # user 1's session.
    assert main.client_for(2).api is None

    with pytest.raises(main.HTTPException) as e:
        main.authed(2)
    assert e.value.status_code == 401


def test_activities_are_fetched_from_the_right_session():
    s1 = fake_session(1, "jordan_garmin")
    s2 = fake_session(2, "alex_garmin")
    s1.activities = lambda **kw: [{"name": "jordan run", "sport": "run"}]
    s2.activities = lambda **kw: [{"name": "alex swim", "sport": "swim"}]
    main._clients[1] = s1
    main._clients[2] = s2

    out1 = main.activities(user_id=1)
    out2 = main.activities(user_id=2)
    assert out1["activities"][0]["name"] == "jordan run"
    assert out2["activities"][0]["name"] == "alex swim"


def test_backfill_buffers_do_not_interleave():
    main._clients[1] = fake_session(1, "jordan_garmin")
    main._clients[2] = fake_session(2, "alex_garmin")
    main._backfill_buffers[1] = [{"id": "jordan-a"}, {"id": "jordan-b"}]
    main._backfill_buffers[2] = [{"id": "alex-a"}]

    d1 = main.drain(user_id=1, max_items=10)
    d2 = main.drain(user_id=2, max_items=10)

    assert [a["id"] for a in d1["activities"]] == ["jordan-a", "jordan-b"]
    assert [a["id"] for a in d2["activities"]] == ["alex-a"]
    # Draining one must not empty the other.
    assert d1["remaining_buffered"] == 0
    assert d2["remaining_buffered"] == 0


def test_drain_is_scoped_when_only_one_user_has_run():
    main._clients[1] = fake_session(1, "jordan_garmin")
    main._clients[2] = fake_session(2, "alex_garmin")
    main._backfill_buffers[1] = [{"id": "jordan-a"}]

    # User 2 never started a backfill: an empty list, not user 1's data.
    assert main.drain(user_id=2, max_items=10)["activities"] == []
    assert main.drain(user_id=1, max_items=10)["activities"] == [{"id": "jordan-a"}]


def test_health_reports_per_user():
    main._clients[1] = fake_session(1, "jordan_garmin")

    both = main.health()
    assert both["connected_users"] == [1]

    one = main.health(user_id=1)
    assert one["authenticated"] is True
    assert one["user_id"] == 1

    other = main.health(user_id=2)
    assert other["authenticated"] is False
    assert other["user_id"] == 2


@pytest.mark.parametrize("uid", [1, 2])
def test_login_never_falls_back_to_server_credentials(monkeypatch, uid):
    monkeypatch.setenv("GARMIN_EMAIL", "someone@example.com")
    monkeypatch.setenv("GARMIN_PASSWORD", "pw")
    # Credentials only ever come from the account's owner.
    with pytest.raises(main.HTTPException) as e:
        main.login(main.LoginRequest(), user_id=uid)
    assert e.value.status_code == 400


def test_logout_only_affects_one_user(tmp_path, monkeypatch):
    import app.client as client_mod
    monkeypatch.setattr(client_mod, "TOKEN_ROOT", str(tmp_path))
    monkeypatch.setattr(main, "TOKEN_ROOT", str(tmp_path))

    for uid in (1, 2):
        c = fake_session(uid, f"user{uid}")
        c.token_dir = str(tmp_path / f"user-{uid}")
        Path(c.token_dir).mkdir(parents=True)
        (Path(c.token_dir) / "token.json").write_text("{}")
        main._clients[uid] = c

    main.logout(user_id=1)

    assert not (tmp_path / "user-1").exists(), "user 1's tokens should be gone"
    assert (tmp_path / "user-2" / "token.json").exists(), "user 2's tokens must survive"
    assert 1 not in main._clients
    assert main._clients[2].api is not None
