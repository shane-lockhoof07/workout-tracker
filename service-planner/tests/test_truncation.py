"""A truncated response must fail, not be silently accepted.

Structured output that hits the token limit comes back as JSON cut off
mid-structure: prose ends mid-sentence and whole fields are missing. Accepting
it produces a reply that looks like the model chose to stop there — which is
exactly what happened in production, where a first-turn onboarding reply ended
at "Three things I can't see in the data:" with no questions attached.
"""

from __future__ import annotations

import sys
from pathlib import Path
from unittest.mock import MagicMock

import pytest

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from app.providers import AnthropicProvider


def fake_response(stop_reason: str, text: str = '{"reply": "hi"}'):
    block = MagicMock()
    block.type = "text"
    block.text = text
    resp = MagicMock()
    resp.stop_reason = stop_reason
    resp.content = [block]
    resp.usage.input_tokens = 100
    resp.usage.output_tokens = 16000
    return resp


def provider_with(resp):
    """A provider whose streamed call yields the given final message.

    Calls are streamed, so the mock has to model the context-manager shape
    rather than a plain create() return.
    """
    p = AnthropicProvider()
    client = MagicMock()
    stream = MagicMock()
    stream.__enter__.return_value.get_final_message.return_value = resp
    stream.__exit__.return_value = False
    client.messages.stream.return_value = stream
    client.beta.messages.stream.return_value = stream
    p._client = client
    return p


def test_truncated_response_raises():
    p = provider_with(fake_response("max_tokens"))
    with pytest.raises(RuntimeError, match="truncated"):
        p.generate(system="s", prompt="p", schema={"type": "object"}, max_tokens=16000)


def test_truncation_error_names_the_limit():
    # The message has to be actionable: the fix is a bigger budget, and the
    # log should say so rather than just "failed".
    p = provider_with(fake_response("max_tokens"))
    with pytest.raises(RuntimeError) as e:
        p.generate(system="s", prompt="p", schema={"type": "object"}, max_tokens=16000)
    assert "16000" in str(e.value)
    assert "16000 output tokens" in str(e.value) or "used 16000" in str(e.value)


def test_refusal_still_raises():
    p = provider_with(fake_response("refusal"))
    with pytest.raises(RuntimeError, match="declined"):
        p.generate(system="s", prompt="p", schema={"type": "object"})


def test_normal_response_passes():
    p = provider_with(fake_response("end_turn"))
    got = p.generate(system="s", prompt="p", schema={"type": "object"})
    assert got.data == {"reply": "hi"}
    assert got.stubbed is False


def test_calls_are_streamed():
    """The SDK rejects a non-streaming request that could run over ten minutes.

    Raising the onboarding budget to 32k crossed that threshold and every call
    failed with "Streaming is required for operations that may take longer
    than 10 minutes" — falling back to the deterministic stub each time.
    Streaming is not an optimisation here; it is what makes a large budget
    legal at all.
    """
    p = provider_with(fake_response("end_turn"))
    p.generate(system="s", prompt="p", schema={"type": "object"}, max_tokens=32000)

    c = p._client
    assert c.messages.stream.called or c.beta.messages.stream.called, "the call was not streamed"
    assert not c.messages.create.called and not c.beta.messages.create.called, (
        "messages.create was used; a large budget will be rejected"
    )


def test_streaming_passes_the_budget_through():
    p = provider_with(fake_response("end_turn"))
    p.generate(system="s", prompt="p", schema={"type": "object"}, max_tokens=32000)
    c = p._client
    call = c.beta.messages.stream.call_args or c.messages.stream.call_args
    assert call.kwargs["max_tokens"] == 32000
