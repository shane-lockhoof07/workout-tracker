"""The worker holds no configuration: every call names its attempts."""

from __future__ import annotations

import logging
import sys
from pathlib import Path
from unittest.mock import MagicMock

import pytest

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from app import providers
from app.providers import AnthropicProvider, NotConfigured, Spec

SECRET = "sk-ant-test-0000000000000000secret"  # gitleaks:allow (fake)


def final(text='{"ok": true}', stop="end_turn", model="claude-opus-5-5"):
    block = MagicMock()
    block.type = "text"
    block.text = text
    resp = MagicMock()
    resp.stop_reason = stop
    resp.content = [block]
    resp.model = model
    resp.usage.input_tokens = 1000
    resp.usage.output_tokens = 500
    return resp


def fake_client(resp):
    client = MagicMock()
    stream = MagicMock()
    stream.__enter__.return_value.get_final_message.return_value = resp
    stream.__exit__.return_value = False
    client.messages.stream.return_value = stream
    client.beta.messages.stream.return_value = stream
    return client


def run(spec_raw, client, monkeypatch, schema=None):
    monkeypatch.setitem(providers.PROVIDERS, "anthropic", AnthropicProvider(client))
    return providers.call("test", system="s", prompt="p", schema=schema or {"type": "object"},
                          ai={"attempts": spec_raw})


@pytest.mark.parametrize("ai", [None, {}, {"attempts": []}])
def test_no_attempts_is_not_configured(ai):
    with pytest.raises(NotConfigured):
        providers.call("week", system="s", prompt="p", schema={}, ai=ai)


def test_unknown_kind_is_rejected():
    with pytest.raises(ValueError):
        Spec.parse({"kind": "mystery", "model": "m"})


def test_refusal_fallback_on_models_that_take_it(monkeypatch):
    client = fake_client(final())
    run([{"kind": "anthropic", "model": "claude-opus-5-5", "api_key": SECRET, "effort": "high"}], client, monkeypatch)
    kwargs = client.beta.messages.stream.call_args.kwargs
    assert kwargs["betas"] == [providers.FALLBACK_BETA]
    assert kwargs["fallbacks"] == "default"
    assert kwargs["output_config"]["effort"] == "high"
    assert kwargs["output_config"]["format"]["type"] == "json_schema"
    client.messages.stream.assert_not_called()


def test_named_fallback_and_off(monkeypatch):
    client = fake_client(final())
    run([{"kind": "anthropic", "model": "claude-opus-5-5", "fallback": "claude-opus-5"}], client, monkeypatch)
    assert client.beta.messages.stream.call_args.kwargs["fallbacks"] == [{"model": "claude-opus-5"}]

    client = fake_client(final(model="claude-opus-5-5"))
    run([{"kind": "anthropic", "model": "claude-opus-5-5", "fallback": "off"}], client, monkeypatch)
    client.beta.messages.stream.assert_not_called()


def test_haiku_has_no_fallback(monkeypatch):
    client = fake_client(final(model="claude-haiku-5-5"))
    result = run([{"kind": "anthropic", "model": "claude-haiku-5-5", "effort": "low"}], client, monkeypatch)
    client.beta.messages.stream.assert_not_called()
    assert result.model == "claude-haiku-5-5"
    assert result.input_tokens == 1000 and result.output_tokens == 500


def test_served_model_is_reported(monkeypatch):
    # After a fallback the response names the model that answered.
    client = fake_client(final(model="claude-opus-5"))
    result = run([{"kind": "anthropic", "model": "claude-opus-5-5"}], client, monkeypatch)
    assert result.model == "claude-opus-5"


def test_backup_runs_after_a_failure(monkeypatch):
    bad = fake_client(final(stop="refusal"))
    good = fake_client(final(model="claude-sonnet-5-5"))
    clients = iter([bad, good])

    class Two(AnthropicProvider):
        def _get(self, spec):
            return next(clients)

    monkeypatch.setitem(providers.PROVIDERS, "anthropic", Two())
    result = providers.call("week", system="s", prompt="p", schema={"type": "object"}, ai={"attempts": [
        {"kind": "anthropic", "model": "claude-opus-5-5", "api_key": SECRET},
        {"kind": "anthropic", "model": "claude-sonnet-5-5", "api_key": SECRET},
    ]})
    assert result.model == "claude-sonnet-5-5"


def test_the_key_never_reaches_logs_or_errors(monkeypatch, caplog):
    client = MagicMock()
    client.beta.messages.stream.side_effect = RuntimeError("boom")
    caplog.set_level(logging.DEBUG)
    with pytest.raises(RuntimeError) as err:
        run([{"kind": "anthropic", "model": "claude-opus-5-5", "api_key": SECRET}], client, monkeypatch)
    assert SECRET not in str(err.value)
    assert SECRET not in caplog.text
    assert SECRET not in repr(Spec.parse({"kind": "anthropic", "model": "m", "api_key": SECRET}))


def test_meta_reports_tokens():
    m = providers.meta(providers.ModelResult(data={}, provider="anthropic", model="x",
                                             input_tokens=3, output_tokens=4))
    assert m["input_tokens"] == 3 and m["output_tokens"] == 4 and m["stubbed"] is False
