"""Two-factor login.

A web UI cannot block on a console prompt, so login returns a half-finished
state and the code arrives in a second request. The failure modes worth
guarding are all about that pending state: leaking it, reusing a rejected one,
or letting one user's login interfere with another's.
"""

from __future__ import annotations

import sys
from pathlib import Path
from unittest.mock import MagicMock, patch

import pytest

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from app.client import GarminClient


def client_with(login_result, resume_ok=True):
    c = GarminClient(user_id=1)
    api = MagicMock()
    api.login.return_value = login_result
    api.display_name = "test_user"
    api.full_name = "Test User"
    if not resume_ok:
        api.resume_login.side_effect = RuntimeError("invalid code")
    return c, api


def test_mfa_required_pauses_rather_than_blocking(tmp_path):
    c, api = client_with(("needs_mfa", {"state": "opaque"}))
    c.token_dir = str(tmp_path)
    with patch("app.client.Garmin", return_value=api):
        got = c.login("a@b.com", "pw")

    assert got["mfa_required"] is True
    assert c._pending is not None, "the half-finished login was not held"
    assert c.api is None, "the session was marked live before the code arrived"


def test_a_normal_login_needs_no_code(tmp_path):
    c, api = client_with((None, None))
    c.token_dir = str(tmp_path)
    with patch("app.client.Garmin", return_value=api):
        got = c.login("a@b.com", "pw")

    assert got["mfa_required"] is False
    assert c._pending is None
    assert c.api is api


def test_submitting_the_code_completes_the_login(tmp_path):
    c, api = client_with(("needs_mfa", {"state": "opaque"}))
    c.token_dir = str(tmp_path)
    with patch("app.client.Garmin", return_value=api):
        c.login("a@b.com", "pw")
    c.submit_mfa("123456")

    api.resume_login.assert_called_once()
    assert c.api is api
    assert c._pending is None, "the pending state outlived the login"


def test_a_rejected_code_clears_the_pending_login(tmp_path):
    # Garmin rejects the state once the code fails. Retrying against it gives
    # a confusing error instead of "wrong code", so it must be discarded.
    c, api = client_with(("needs_mfa", {"state": "opaque"}), resume_ok=False)
    c.token_dir = str(tmp_path)
    with patch("app.client.Garmin", return_value=api):
        c.login("a@b.com", "pw")

    with pytest.raises(RuntimeError):
        c.submit_mfa("000000")
    assert c._pending is None, "a rejected login was left pending"
    assert c.api is None


def test_a_code_with_no_pending_login_is_refused():
    c = GarminClient(user_id=1)
    with pytest.raises(RuntimeError, match="no login"):
        c.submit_mfa("123456")


def test_the_code_is_trimmed(tmp_path):
    # People paste codes with whitespace.
    c, api = client_with(("needs_mfa", {"state": "opaque"}))
    c.token_dir = str(tmp_path)
    with patch("app.client.Garmin", return_value=api):
        c.login("a@b.com", "pw")
    c.submit_mfa("  123456 \n")
    assert api.resume_login.call_args[0][1] == "123456"


def test_pending_logins_do_not_cross_users(tmp_path):
    # Sessions are per user; one person's paused login must not be completable
    # by the other's code.
    a, api_a = client_with(("needs_mfa", {"state": "A"}))
    b = GarminClient(user_id=2)
    a.token_dir = str(tmp_path / "1")
    with patch("app.client.Garmin", return_value=api_a):
        a.login("a@b.com", "pw")

    assert a._pending is not None
    assert b._pending is None
    with pytest.raises(RuntimeError):
        b.submit_mfa("123456")


def test_resume_requests_mfa_capability(tmp_path):
    """resume() must pass return_on_mfa, not just login().

    Without it the library falls back to a blocking console prompt the moment a
    stored token needs re-verification. There is no console, so it raises and
    the handler reports "no usable token" — an MFA account appears to lose its
    connection on every restart despite a good token on disk.
    """
    c = GarminClient(user_id=2)
    c.token_dir = str(tmp_path)
    api = MagicMock()
    api.login.return_value = (None, None)
    api.display_name = "alex"

    with patch("app.client.Garmin", return_value=api) as ctor:
        assert c.resume() is True

    kwargs = ctor.call_args.kwargs
    assert kwargs.get("return_on_mfa") is True, (
        "resume() constructed Garmin without return_on_mfa"
    )


def test_a_token_needing_a_code_is_reported_as_such(tmp_path):
    # Not the same as having no token: asking for the password again would be
    # wrong, and reads as the connection having been lost.
    c = GarminClient(user_id=2)
    c.token_dir = str(tmp_path)
    api = MagicMock()
    api.login.return_value = ("needs_mfa", {"state": "x"})

    with patch("app.client.Garmin", return_value=api):
        assert c.resume() is False
        st = c.token_status()

    assert st["authenticated"] is False
    assert st.get("mfa_required") is True, "the code prompt was not surfaced"
    assert c._pending is not None, "the partial login was discarded"


# --- token persistence -----------------------------------------------------
#
# The bug these guard: with return_on_mfa=True the library returns the pending
# client_state *before* reaching its own dump(), and resume_login() takes no
# tokenstore and writes nothing. An MFA account therefore authenticated
# perfectly and saved nothing — working until the pod restarted, then looking
# like the deploy had broken Garmin. A non-MFA account was unaffected, which is
# why only one of two users kept losing their connection.
#
# MagicMock would auto-create api.client.dump and pass without writing a byte,
# so these assert on files actually appearing on disk.


class RecordingClient:
    """Stands in for the library's token client, writing like it does."""

    def __init__(self) -> None:
        self.dumped_to: str | None = None

    def dump(self, path: str) -> None:
        self.dumped_to = path
        Path(path).mkdir(parents=True, exist_ok=True)
        (Path(path) / "garmin_tokens.json").write_text('{"di_refresh_token": "x"}')


def api_that_records(tmp_path):
    api = MagicMock()
    api.client = RecordingClient()
    api.display_name = "alex-uuid"
    api.full_name = "Alex"
    return api


def test_mfa_login_writes_a_token_to_disk(tmp_path):
    """The regression that lost Alex's connection on every redeploy."""
    c = GarminClient(user_id=2)
    c.token_dir = str(tmp_path / "user-2")
    api = api_that_records(tmp_path)
    c._pending = (api, {"state": "opaque"})

    status = c.submit_mfa("123456")

    assert api.client.dumped_to == c.token_dir, "the MFA path never persisted"
    assert (Path(c.token_dir) / "garmin_tokens.json").exists()
    assert status["token_persisted"] is True
    assert "warning" not in status


def test_a_restart_can_resume_an_mfa_login(tmp_path):
    """What the previous test is ultimately protecting: surviving a restart."""
    c = GarminClient(user_id=2)
    c.token_dir = str(tmp_path / "user-2")
    c._pending = (api_that_records(tmp_path), {"state": "opaque"})
    c.submit_mfa("123456")

    # A fresh process, same volume.
    fresh = GarminClient(user_id=2)
    fresh.token_dir = str(tmp_path / "user-2")
    assert fresh.token_persisted() is True


def test_a_login_that_cannot_persist_says_so(tmp_path):
    """A write failure must be reported, not swallowed into a healthy status."""
    c = GarminClient(user_id=2)
    c.token_dir = str(tmp_path / "user-2")
    api = MagicMock()
    api.client.dump.side_effect = OSError("read-only file system")
    api.display_name = "alex-uuid"
    api.full_name = "Alex"
    c._pending = (api, {"state": "opaque"})

    status = c.submit_mfa("123456")

    # The session is usable now, and the caller is told it will not last.
    assert status["authenticated"] is True
    assert status["token_persisted"] is False
    assert "warning" in status
