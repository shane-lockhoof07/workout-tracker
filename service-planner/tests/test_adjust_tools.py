"""Reading a message with tools: one turn, by a local model only."""

import re
from pathlib import Path

import pytest

from app import providers, split
from app.providers import CallFailed, NotConfigured, OllamaProvider

BRIEF = {"days": ["2026-12-13 Sunday", "2026-12-14 Monday"]}
CALL = {"function": {"name": "keep_free", "arguments": {"date": "2026-12-14"}}}


def turn(monkeypatch, reply, kind="ollama"):
    sent = []

    def post(method, url, body):
        sent.append(body)
        if isinstance(reply, Exception):
            raise reply
        return reply

    monkeypatch.setitem(providers.PROVIDERS, "ollama", OllamaProvider(post=post))
    ai = {"attempts": [{"kind": kind, "model": "m", "api_key": "secret"}]}
    out = providers.call_turn("chat", system="s", messages=[{"role": "user", "content": "hi"}],
                              tools=split.adjust_tools(BRIEF), max_tokens=900, ai=ai)
    return out, sent


def test_a_turn_returns_what_was_said_and_called(monkeypatch):
    out, sent = turn(monkeypatch, {"message": {"content": "", "tool_calls": [CALL]}, "eval_count": 9})
    assert out.data == {"content": "", "tool_calls": [CALL]} and out.output_tokens == 9
    body = sent[0]
    assert body["messages"][0] == {"role": "system", "content": "s"} and "format" not in body
    assert body["think"] is False and len(body["tools"]) == len(split.adjust_tools(BRIEF))
    assert out.log["attempts"][0]["ok"] and "secret" not in str(out.log)


def test_only_a_local_model_reads_with_tools(monkeypatch):
    with pytest.raises(NotConfigured):
        turn(monkeypatch, {}, kind="anthropic")


def test_a_failed_turn_is_logged(monkeypatch):
    with pytest.raises(CallFailed) as e:
        turn(monkeypatch, RuntimeError("ollama 500: no"))
    assert e.value.log["attempts"][0]["ok"] is False


def test_dates_are_limited_to_the_week():
    for t in split.adjust_tools(BRIEF):
        date = t["function"]["parameters"]["properties"].get("date")
        assert date is None or date["enum"] == ["2026-12-13", "2026-12-14"]


def test_go_carries_out_every_tool():
    go = Path(__file__).resolve().parents[2] / "api-go/internal/adjust_tools.go"
    text = go.read_text(encoding="utf-8")
    done = set(re.findall(r'\tcase "(\w+)":', text[text.index("func (d *weekDraft) do("):]))
    assert done == {t["function"]["name"] for t in split.adjust_tools(BRIEF)}
