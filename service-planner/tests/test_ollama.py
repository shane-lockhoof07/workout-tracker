"""The Ollama provider: context size, thinking, truncation."""

from __future__ import annotations

import sys
from pathlib import Path

import pytest

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from app.providers import (OLLAMA_MAX_CONTEXT, OLLAMA_THINKING_TOKENS, OllamaProvider, Spec, TruncatedResponse,
                           ollama_context)

HUB = {"url": "http://hub:8080", "token": "mh_x", "priority": "interactive"}


def run(reply, effort="", base_url="http://gpu:11434/v1", fail_think=False):
    sent = []

    def post(method, url, body):
        sent.append((url, dict(body)))
        if fail_think and "think" in body:
            raise RuntimeError('ollama 400: {"error":"\\"m\\" does not support thinking"}')
        return reply

    p = OllamaProvider(post=post)
    spec = Spec(kind="ollama", model="m", base_url=base_url, effort=effort)
    out = p.generate(system="s" * 3000, prompt="p" * 9000, schema={"type": "object", "maxItems": 3},
                     model="m", effort=effort, max_tokens=8000, spec=spec)
    return out, sent


OK = {"message": {"content": '{"a": 1}'}, "done_reason": "stop",
      "prompt_eval_count": 4000, "eval_count": 900}


def test_native_endpoint_with_room_for_prompt_and_output():
    out, sent = run(OK)
    url, body = sent[0]
    assert url == "http://gpu:11434/api/chat"
    assert body["options"]["num_ctx"] >= 4000 + 8000
    assert body["options"]["num_ctx"] % 4096 == 0
    assert body["options"]["num_predict"] == 8000
    assert body["format"] == {"type": "object"}  # sanitised
    assert body["stream"] is False
    assert out.data == {"a": 1} and out.input_tokens == 4000 and out.output_tokens == 900


def test_thinking_off_unless_effort_asks():
    _, sent = run(OK)
    assert sent[0][1]["think"] is False
    _, sent = run(OK, effort="high")
    assert sent[0][1]["think"] is True
    _, sent = run(OK, effort="none")
    assert sent[0][1]["think"] is False


def test_model_without_thinking_is_retried_without_the_flag():
    out, sent = run(OK, fail_think=True)
    assert len(sent) == 2 and "think" not in sent[1][1]
    assert out.data == {"a": 1}


def test_length_stop_is_a_truncation():
    with pytest.raises(TruncatedResponse):
        run({"message": {"content": '{"a": '}, "done_reason": "length"})


def test_context_is_capped():
    assert ollama_context("x" * 10_000_000, "", 8000) == OLLAMA_MAX_CONTEXT


class FakeHub:
    """model-hub's queue: a request goes in, polls see it finish."""

    def __init__(self, polls):
        self.polls = list(polls)
        self.calls = []

    def __call__(self, method, url, body):
        self.calls.append((method, url, body))
        if method == "POST":
            return {"id": 7, "state": "queued"}
        if method == "GET":
            return self.polls.pop(0)
        return {}


def hub_run(fake, clock=None):
    p = OllamaProvider(post=fake, clock=clock or (lambda: 0.0))
    spec = Spec(kind="ollama", model="m", hub=dict(HUB), route="week")
    return p.generate(system="s", prompt="p", schema={"type": "object"}, model="m",
                      max_tokens=8000, spec=spec)


def test_hub_queues_a_chat_request_and_waits_for_it():
    fake = FakeHub([{"id": 7, "state": "queued", "position": 2},
                    {"id": 7, "state": "done", "result": OK}])
    out = hub_run(fake)
    assert out.data == {"a": 1}
    method, url, body = fake.calls[0]
    assert (method, url) == ("POST", "http://hub:8080/api/requests")
    assert body["endpoint"] == "chat" and body["priority"] == "interactive"
    assert body["kind"] == "week" and body["ref"] == "workout-tracker:week"
    assert body["body"]["options"]["num_ctx"] >= 8000
    assert fake.calls[1][1].startswith("http://hub:8080/api/requests/7?wait=")


def test_hub_failure_is_an_error():
    fake = FakeHub([{"id": 7, "state": "failed", "error": "timed out after 10m0s"}])
    with pytest.raises(RuntimeError, match="timed out"):
        hub_run(fake)


def test_hub_request_withdrawn_past_the_deadline():
    t = iter([0.0, 0.0, 700.0])
    fake = FakeHub([{"id": 7, "state": "queued", "held": "big_model_window"}])
    with pytest.raises(RuntimeError, match="big_model_window"):
        hub_run(fake, clock=lambda: next(t))
    assert fake.calls[-1][0] == "DELETE"


def test_a_model_held_for_tonight_is_not_waited_for():
    fake = FakeHub([{"id": 7, "state": "queued", "held": "big_model_window"}])
    with pytest.raises(RuntimeError, match="big_model_window"):
        hub_run(fake)  # the clock never moves
    assert [c[0] for c in fake.calls] == ["POST", "GET", "DELETE"]


def test_hub_parsed_only_when_complete():
    assert Spec.parse({"kind": "ollama", "model": "m", "hub": {"url": "http://h/"}}).hub is None
    s = Spec.parse({"kind": "ollama", "model": "m",
                    "hub": {"url": "http://h/", "token": "mh_secret", "priority": "urgent"}})
    assert s.hub == {"url": "http://h", "token": "mh_secret", "priority": "bulk"}
    assert "mh_secret" not in repr(s)


def test_thinking_has_its_own_room():
    """Ollama counts thinking as output, so it comes on top of the budget."""
    for effort, extra in (("", 0), ("none", 0), ("high", OLLAMA_THINKING_TOKENS)):
        _, sent = run(OK, effort=effort)
        assert sent[0][1]["options"]["num_predict"] == 8000 + extra
