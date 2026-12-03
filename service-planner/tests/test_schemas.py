"""Every schema must be acceptable to structured outputs.

This exists because a single unsupported keyword — `maxItems` — made every
Opus and Sonnet call return 400 for hours. The service fell back to its
deterministic stub each time, so the app kept working and kept producing
plausible-looking output. Nothing surfaced as broken.

A schema error is only visible in a provider log, which is exactly the place
nobody looks when the app appears to work.
"""

from __future__ import annotations

import sys
from pathlib import Path

import pytest

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from app import prompts
from app.providers import UNSUPPORTED_SCHEMA_KEYS, sanitise_schema

ALL_SCHEMAS = {
    "assessment": prompts.ASSESSMENT_SCHEMA,
    "chat": prompts.CHAT_SCHEMA,
    "onboarding": prompts.ONBOARDING_SCHEMA,
    "prediction": prompts.PREDICTION_SCHEMA,
    "block": prompts.BLOCK_SCHEMA,
    "week": prompts.WEEK_SCHEMA,
    "revision": prompts.REVISION_SCHEMA,
}


def walk(node, path="$"):
    """Yield (path, key) for every key in a nested schema."""
    if isinstance(node, dict):
        for k, v in node.items():
            yield path, k
            yield from walk(v, f"{path}.{k}")
    elif isinstance(node, list):
        for i, v in enumerate(node):
            yield from walk(v, f"{path}[{i}]")


@pytest.mark.parametrize("name", sorted(ALL_SCHEMAS))
def test_schema_carries_no_unsupported_keywords(name):
    offenders = [
        f"{path}.{key}"
        for path, key in walk(ALL_SCHEMAS[name])
        if key in UNSUPPORTED_SCHEMA_KEYS
    ]
    assert not offenders, (
        f"{name} schema contains keywords structured outputs reject: {offenders}. "
        "Express the constraint in a description instead."
    )


@pytest.mark.parametrize("name", sorted(ALL_SCHEMAS))
def test_sanitiser_removes_them_anyway(name):
    """Defence in depth: even if one slips into a schema, it must not ship."""
    dirty = dict(ALL_SCHEMAS[name])
    dirty["properties"] = dict(dirty.get("properties", {}))
    dirty["properties"]["_injected"] = {
        "type": "array", "maxItems": 3, "minItems": 1,
        "items": {"type": "string", "maxLength": 10},
    }
    clean = sanitise_schema(dirty)
    leftover = [k for _, k in walk(clean) if k in UNSUPPORTED_SCHEMA_KEYS]
    assert not leftover, f"sanitiser left {leftover} in the {name} schema"


@pytest.mark.parametrize("name", sorted(ALL_SCHEMAS))
def test_sanitiser_preserves_structure(name):
    """Stripping must not remove the parts that carry meaning."""
    original = ALL_SCHEMAS[name]
    clean = sanitise_schema(original)

    assert clean["type"] == original["type"]
    assert set(clean["properties"]) == set(original["properties"])
    assert clean.get("required") == original.get("required")

    # Descriptions are how the constraints survive; losing them would make the
    # strip a silent quality regression.
    def descriptions(node):
        out = []
        if isinstance(node, dict):
            for k, v in node.items():
                if k == "description" and isinstance(v, str):
                    out.append(v)
                out.extend(descriptions(v))
        elif isinstance(node, list):
            for v in node:
                out.extend(descriptions(v))
        return out

    assert len(descriptions(clean)) == len(descriptions(original))


def test_item_limits_survive_as_prose():
    """The limits were real constraints; they must still reach the model."""
    text = str(prompts.ASSESSMENT_SCHEMA)
    assert "At most four" in text, "the recommendation limit was lost entirely"
    assert "At most three" in text, "the risk limit was lost entirely"


# --- brick sessions ---------------------------------------------------------
#
# A brick — running immediately off the bike — is the most race-specific
# session a triathlete does, and the one most often left out of a generated
# week because on a calendar it looks like two sessions rather than one. A
# 70.3 plan that never teaches running on ridden legs leaves the athlete to
# discover that in the first mile of the race.


def test_week_prompt_asks_for_bricks():
    from app import prompts

    assert "brick" in prompts.WEEK_SYSTEM.lower(), (
        "the week prompt must ask for bricks; without it a triathlon plan "
        "quietly never includes one"
    )


def test_brick_instruction_matches_the_schema():
    """The prompt tells the model to log a brick as `bike`. That has to be true."""
    from app import prompts

    enum = prompts.WEEK_SCHEMA["properties"]["sessions"]["items"]["properties"]["sport"]["enum"]
    assert "bike" in enum
    # If a brick sport is ever added, the prompt's "there is no brick sport"
    # line becomes a lie and has to change with it.
    assert "brick" not in enum, (
        "a brick sport was added to the schema — update WEEK_SYSTEM, which "
        "currently tells the model to use `bike` instead"
    )


def test_chat_prompt_does_not_duplicate_the_brick_rule():
    """Revision is a different job from writing a week from scratch.

    CHAT_SYSTEM adjusts an existing week in response to what the athlete says;
    telling it to add bricks would have it inserting sessions nobody asked for.
    """
    from app import prompts

    assert "brick" not in prompts.CHAT_SYSTEM.lower()
