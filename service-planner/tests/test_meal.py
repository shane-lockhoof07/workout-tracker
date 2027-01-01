"""Reading what was different about a meal, and loading its small model."""

import pytest
from fastapi import HTTPException

from app import main, meal, providers
from app.providers import OllamaProvider, Spec

HUB = {"url": "http://hub:8080", "token": "mh_x", "priority": "interactive"}


def test_only_the_meals_own_lines_can_be_named():
    s = meal.schema({"lines": [{"n": 1, "food": "rice"}, {"n": 2, "food": "beans"}]})
    assert s["properties"]["changes"]["items"]["properties"]["line"]["enum"] == [0, 1, 2]
    assert "enum" not in meal.SCHEMA["properties"]["changes"]["items"]["properties"]["line"]


def test_every_action_is_explained():
    for a in meal.SCHEMA["properties"]["changes"]["items"]["properties"]["action"]["enum"]:
        assert f"`{a}`" in meal.SYSTEM


def test_model_hub_is_asked_for_a_stand_in():
    calls = []
    p = OllamaProvider(post=lambda *a: calls.append(a) or {})
    assert p.warm(Spec(kind="ollama", model="qwen3.5:4b", hub=dict(HUB)))
    assert calls == [("PUT", "http://hub:8080/api/stand-in", {"model": "qwen3.5:4b", "minutes": 5})]


def test_nothing_stands_in_for_the_kept_model_or_without_model_hub():
    calls = []
    p = OllamaProvider(post=lambda *a: calls.append(a) or {})
    assert not p.warm(Spec(kind="ollama", model="gemma4:26b", hub=dict(HUB)))
    assert not p.warm(Spec(kind="ollama", model="qwen3.5:4b"))
    assert calls == []


def test_a_meal_is_not_waited_for_as_long_as_a_week():
    t = iter([0.0, 0.0, 130.0])
    sent = []

    def post(method, url, body):
        sent.append(method)
        return {"id": 7, "state": "queued"}

    p = OllamaProvider(post=post, clock=lambda: next(t))
    with pytest.raises(RuntimeError, match="not done in time"):
        p.generate(system="s", prompt="p", schema={"type": "object"}, model="m", max_tokens=700,
                   spec=Spec(kind="ollama", model="m", hub=dict(HUB), route="meal"))
    assert sent[-1] == "DELETE"


def test_warming_that_fails_is_an_error_for_go_to_ignore(monkeypatch):
    def refuse(*_a, **_k):
        raise RuntimeError("model-hub 409: taken")

    monkeypatch.setattr(providers.PROVIDERS["ollama"], "_http", refuse)
    ai = {"attempts": [{"kind": "ollama", "model": "qwen3.5:4b", "hub": HUB}]}
    with pytest.raises(HTTPException) as e:
        main.warm(main.WarmRequest(ai=ai))
    assert e.value.status_code == 503 and "mh_x" not in str(e.value.detail)
