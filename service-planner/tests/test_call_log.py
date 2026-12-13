"""Every attempt is reported back, failed ones included, and never a key."""

from __future__ import annotations

import json
import sys
from pathlib import Path

import pytest

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from app import main, providers
from app.providers import CallFailed, OllamaProvider

SECRET = "sk-test-0000000000000000secret"  # gitleaks:allow (fake)
ATTEMPT = {"kind": "ollama", "model": "gemma4:26b", "api_key": SECRET, "effort": "none"}


def replies(monkeypatch, *items):
    queue = iter(items)

    def post(method, url, body):
        item = next(queue)
        if isinstance(item, Exception):
            raise item
        return item

    monkeypatch.setitem(providers.PROVIDERS, "ollama", OllamaProvider(post))


def reply(text, reason="stop"):
    return {"message": {"content": text}, "done_reason": reason,
            "prompt_eval_count": 70, "eval_count": 9}


def call(attempts=1):
    return providers.call("week", system="rules", prompt="brief", schema={"type": "object"},
                          max_tokens=2000, ai={"attempts": [ATTEMPT] * attempts})


def test_a_success_reports_what_was_asked_and_answered(monkeypatch):
    replies(monkeypatch, reply('{"ok": true}'))
    log = providers.meta(call())["call_log"]
    assert (log["system"], log["prompt"]) == ("rules", "brief")
    assert json.loads(log["schema"]) == {"type": "object"}
    [a] = log["attempts"]
    assert a["ok"] and a["response"] == '{"ok": true}' and a["max_tokens"] == 2000
    assert (a["input_tokens"], a["output_tokens"]) == (70, 9)


def test_a_truncated_first_try_is_kept_beside_the_retry(monkeypatch):
    replies(monkeypatch, reply('{"ok": tr', "length"), reply('{"ok": true}'))
    first, second = call().log["attempts"]
    assert not first["ok"] and first["response"] == '{"ok": tr' and "truncated" in first["error"]
    assert second["ok"] and second["max_tokens"] == 4000


def test_a_reply_that_is_not_json_keeps_its_text(monkeypatch):
    replies(monkeypatch, reply("Sure! Here is your week"))
    with pytest.raises(CallFailed) as e:
        call()
    [a] = e.value.log["attempts"]
    assert a["response"] == "Sure! Here is your week" and "not valid JSON" in a["error"]


def test_a_failed_route_returns_the_log_and_no_key(monkeypatch):
    replies(monkeypatch, RuntimeError("ollama 500: boom"), RuntimeError("ollama 500: again"))
    with pytest.raises(main.HTTPException) as e:
        main.assessment(main.AssessmentRequest(ai={"attempts": [ATTEMPT, ATTEMPT]}, brief={"x": 1}))
    resp = main.failed(None, e.value)
    body = json.loads(resp.body)
    assert resp.status_code == 503 and "boom" in body["detail"]
    assert [a["ok"] for a in body["call_log"]["attempts"]] == [False, False]
    assert SECRET not in resp.body.decode()
