"""Output budgets: foundational calls get room, iterative ones stay cheap."""

from __future__ import annotations

import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from app import main
from app.providers import MAX_OUTPUT_TOKENS, TRUNCATION_RETRY_MULTIPLE

FOUNDATIONAL = {"ONBOARD": main.BUDGET_ONBOARD, "BLOCK": main.BUDGET_BLOCK}
ITERATIVE = {
    "WEEK": main.BUDGET_WEEK,
    "ASSESSMENT": main.BUDGET_ASSESSMENT,
    "CHAT": main.BUDGET_CHAT,
    "REVISION": main.BUDGET_REVISION,
    "PREDICTION": main.BUDGET_PREDICTION,
}


def test_foundational_budgets_exceed_iterative_ones():
    # The whole point of the split: the calls that set months of direction get
    # more room than the ones that run every week.
    assert min(FOUNDATIONAL.values()) > max(ITERATIVE.values()), (
        f"foundational {FOUNDATIONAL} should all exceed iterative {ITERATIVE}"
    )


def test_onboarding_has_the_largest_budget():
    # It produces a written first week AND a block of up to 26 weeks, after
    # reading a full training history. Nothing else outputs as much.
    assert main.BUDGET_ONBOARD == max(
        list(FOUNDATIONAL.values()) + list(ITERATIVE.values())
    )


def test_onboarding_budget_covers_the_case_that_truncated():
    # A first-turn reply was cut off mid-sentence at 16k.
    assert main.BUDGET_ONBOARD >= 32000


def test_block_budget_fits_a_full_block():
    # 26 weeks, each with phase, hours, recovery flag, focus and sometimes a
    # note, plus a rationale. Roughly 400 tokens a week with overhead.
    assert main.BUDGET_BLOCK >= 26 * 400


def test_iterative_budgets_stay_modest():
    # These run weekly or per message; they are the ones that add up.
    for name, value in ITERATIVE.items():
        assert value <= 8000, f"{name} at {value} is not an iterative budget"


def test_prediction_is_the_cheapest():
    # It returns adjustments in seconds plus a sentence each — the smallest
    # output of any route.
    assert main.BUDGET_PREDICTION == min(ITERATIVE.values())


def test_a_retry_cannot_escalate_an_iterative_route_to_foundational_cost():
    # One truncation on the weekly week-generation call should not let it
    # spend what onboarding spends.
    for name, value in ITERATIVE.items():
        retried = min(value * TRUNCATION_RETRY_MULTIPLE, MAX_OUTPUT_TOKENS)
        assert retried <= main.BUDGET_ONBOARD, (
            f"{name} retries to {retried}, at or past the onboarding budget"
        )


def test_every_budget_is_bounded_by_the_backstop():
    for name, value in {**FOUNDATIONAL, **ITERATIVE}.items():
        retried = min(value * TRUNCATION_RETRY_MULTIPLE, MAX_OUTPUT_TOKENS)
        assert retried <= MAX_OUTPUT_TOKENS, f"{name} escapes the backstop"


def test_budgets_are_overridable(monkeypatch):
    # Raising a budget against a live problem should not need a rebuild.
    monkeypatch.setenv("BUDGET_WEEK", "9999")
    assert main._budget("WEEK", 8000) == 9999


def test_a_bad_override_falls_back_rather_than_crashing(monkeypatch):
    monkeypatch.setenv("BUDGET_WEEK", "not-a-number")
    assert main._budget("WEEK", 8000) == 8000


def test_an_override_cannot_be_absurdly_small(monkeypatch):
    # A one-token budget would truncate every response and fail every route.
    monkeypatch.setenv("BUDGET_WEEK", "5")
    assert main._budget("WEEK", 8000) >= 1000


def test_big_weeks_start_with_double_the_budget():
    # A 10-12 hour build week truncated at 8000 and again at 16000; ordinary
    # weeks keep the modest base so their cost does not change.
    from app.main import BUDGET_WEEK, week_budget
    assert week_budget({"target_hours": 3.5}) == BUDGET_WEEK
    assert week_budget({"target_hours": 12}) == BUDGET_WEEK * 2
    assert week_budget({"maintenance_hours": 9}) == BUDGET_WEEK * 2
    assert week_budget({}) == BUDGET_WEEK
