"""HTTP surface for the planner.

Go calls this; nothing else should. Go has its own answer for every endpoint
(the built-in planner, or for the split planner's endpoints the week it laid
out and filled itself), so it can fall back whenever this service is
unreachable or unconfigured.
"""

from __future__ import annotations

import json
import logging
import os
from typing import Any

from fastapi import FastAPI, HTTPException, Request
from fastapi.responses import JSONResponse
from pydantic import BaseModel

from . import prompts, providers, split

logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(message)s")
log = logging.getLogger(__name__)

# Output budgets, per route.
#
# Two tiers, and the split is about how often a call runs against how long its
# output lives:
#
#   Foundational — runs once or twice per athlete per season, and sets the
#   direction for months. A truncated answer here costs a bad plan, so these
#   get room to think and room to write. On a reasoning model the budget is
#   shared with the model's own reasoning, and a rich profile can consume most
#   of it before a single word of output is written.
#
#   Iterative — runs weekly or per message, inside an envelope the
#   foundational calls already fixed. These are the ones that add up, and they
#   are working with far less to decide, so a smaller budget produces the same
#   answer for less money.
#
# You are billed for tokens used, not for the ceiling. These caps exist to stop
# a runaway generation, not to ration a normal one — which is why the
# foundational numbers are generous rather than tuned to the average case.

# Each is overridable by environment variable, so a budget can be raised
# against a live problem without a rebuild.
def _budget(name: str, default: int) -> int:
    try:
        return max(1000, int(os.getenv(f"BUDGET_{name}", default)))
    except ValueError:
        log.warning("BUDGET_%s is not a number; using %d", name, default)
        return default


# --- foundational: once per athlete, or once per block ---------------------
# A first week of written sessions plus a block of up to 26 weeks, after Opus
# has read a full training history. 16k truncated this mid-sentence in
# practice.
BUDGET_ONBOARD = _budget("ONBOARD", 32000)
# 26 week objects with phase, hours, focus and a rationale.
BUDGET_BLOCK = _budget("BLOCK", 12000)

# --- iterative: weekly, or per message -------------------------------------
# One week of written sessions. The block already decided the hours and the
# focus, so this is filling in a shape rather than choosing one.
BUDGET_WEEK = _budget("WEEK", 8000)

# Weeks at or above this many hours start at double the week budget. A 10–12
# hour build week with zones in every step truncated at 8000 and again on the
# 16000 retry — reasoning shares the budget with the output — and fell back
# to the built-in generator. The base stays modest so ordinary weeks cost
# what they always did; only the big ones get the room they need.
BIG_WEEK_HOURS = 8.0


def week_budget(brief: dict[str, Any]) -> int:
    """The token budget for one week: doubled for big weeks."""
    hours = brief.get("target_hours") or brief.get("maintenance_hours") or 0
    try:
        hours = float(hours)
    except (TypeError, ValueError):
        hours = 0
    return BUDGET_WEEK * 2 if hours >= BIG_WEEK_HOURS else BUDGET_WEEK
# A judgment on an event brief. Prose plus a handful of recommendations.
BUDGET_ASSESSMENT = _budget("ASSESSMENT", 4000)
# A rewritten week plus the reasoning for the changes.
BUDGET_CHAT = _budget("CHAT", 8000)
# Whether the remaining weeks should change, and which. Usually "no change".
BUDGET_REVISION = _budget("REVISION", 6000)
# Adjustments in seconds plus reasoning — the smallest output of any route.
BUDGET_PREDICTION = _budget("PREDICTION", 3000)

app = FastAPI(title="service-planner")


@app.exception_handler(HTTPException)
def failed(_: Request, exc: HTTPException) -> JSONResponse:
    """An error, with the record of the attempts behind it for the API to log."""
    body: dict[str, Any] = {"detail": exc.detail}
    if isinstance(exc.__cause__, providers.CallFailed):
        body["call_log"] = exc.__cause__.log
    return JSONResponse(body, status_code=exc.status_code, headers=exc.headers)


@app.get("/health")
def health() -> dict[str, Any]:
    # Nothing to report beyond being up: the configuration lives in the API.
    return {"status": "ok"}


class TestRequest(BaseModel):
    ai: dict[str, Any] | None = None


@app.post("/test")
def test(req: TestRequest) -> dict[str, Any]:
    """A tiny call, for the admin page's "test this provider"."""
    try:
        result = providers.call(
            ai=req.ai, route="test",
            system="You check that a connection works.",
            prompt='Reply with {"ok": true}.',
            schema={"type": "object", "properties": {"ok": {"type": "boolean"}},
                    "required": ["ok"], "additionalProperties": False},
            max_tokens=2000,
        )
    except Exception as e:  # noqa: BLE001
        raise HTTPException(503, f"test failed: {e}") from e
    return {**result.data, **providers.meta(result)}


class AssessmentRequest(BaseModel):
    # The attempts to make (provider, model, key), from the Go API.
    ai: dict[str, Any] | None = None
    brief: dict[str, Any]


@app.post("/assessment")
def assessment(req: AssessmentRequest) -> dict[str, Any]:
    """Judgment on an event brief. Every number in the brief is already computed."""
    try:
        result = providers.call(
            ai=req.ai, route="assessment",
            system=prompts.ASSESSMENT_SYSTEM,
            prompt=(
                "Assess this athlete's preparation.\n\n"
                + json.dumps(req.brief, indent=2)
            ),
            schema=prompts.ASSESSMENT_SCHEMA,
            max_tokens=BUDGET_ASSESSMENT,
        )
    except Exception as e:  # noqa: BLE001 — Go falls back to its own stub
        raise HTTPException(503, f"assessment unavailable: {e}") from e

    return {
        **result.data,
        **providers.meta(result),
    }


class ChatRequest(BaseModel):
    # The attempts to make (provider, model, key), from the Go API.
    ai: dict[str, Any] | None = None
    message: str
    history: list[dict[str, Any]] = []
    sessions: list[dict[str, Any]] = []
    context: dict[str, Any] = {}


@app.post("/chat")
def chat(req: ChatRequest) -> dict[str, Any]:
    """Conversational replan. The working week goes in and comes back whole."""
    turns = "\n".join(
        f"{m.get('role', 'user')}: {m.get('text', '')}" for m in req.history[-8:]
    )
    prompt = (
        f"Current week:\n{json.dumps(req.sessions, indent=2)}\n\n"
        f"Context:\n{json.dumps(req.context, indent=2)}\n\n"
        + (f"Conversation so far:\n{turns}\n\n" if turns else "")
        + f"The athlete says: {req.message}"
    )
    try:
        result = providers.call(
            ai=req.ai, route="chat", system=prompts.CHAT_SYSTEM, prompt=prompt,
            schema=prompts.CHAT_SCHEMA, max_tokens=BUDGET_CHAT,
        )
    except Exception as e:  # noqa: BLE001
        raise HTTPException(503, f"chat unavailable: {e}") from e

    return {
        **result.data,
        **providers.meta(result),
    }


class OnboardRequest(BaseModel):
    # The attempts to make (provider, model, key), from the Go API.
    ai: dict[str, Any] | None = None
    message: str = ""
    history: list[dict[str, Any]] = []
    profile: dict[str, Any] = {}
    # Events the athlete has already entered, and how many weeks until each.
    # Without these the model cannot design the block that week one belongs to.
    events: list[dict[str, Any]] = []


@app.post("/onboard")
def onboard(req: OnboardRequest) -> dict[str, Any]:
    """First-run setup: read the history, ask what is missing, then plan."""
    turns = "\n".join(
        f"{m.get('role', 'user')}: {m.get('text', '')}" for m in req.history[-10:]
    )
    prompt = (
        f"What their Garmin history shows:\n{json.dumps(req.profile, indent=2)}\n\n"
        + (f"Events they are targeting:\n{json.dumps(req.events, indent=2)}\n\n"
           if req.events else "They have not entered a target event yet.\n\n")
        + (f"Conversation so far:\n{turns}\n\n" if turns else "")
        + (f"They just said: {req.message}" if req.message
           else "Open the conversation. Lead with what their history already tells you.")
    )
    try:
        # Its own route, not "chat": this call produces the block that sets
        # months of direction, and should not be retuned by a change aimed at
        # the replan conversation.
        result = providers.call(
            ai=req.ai, route="onboard", system=prompts.ONBOARDING_SYSTEM, prompt=prompt,
            schema=prompts.ONBOARDING_SCHEMA,
            max_tokens=BUDGET_ONBOARD,
        )
    except Exception as e:  # noqa: BLE001
        raise HTTPException(503, f"onboarding unavailable: {e}") from e

    return {
        **result.data,
        **providers.meta(result),
    }


class PredictionRequest(BaseModel):
    # The attempts to make (provider, model, key), from the Go API.
    ai: dict[str, Any] | None = None
    brief: dict[str, Any]


@app.post("/prediction")
def prediction(req: PredictionRequest) -> dict[str, Any]:
    """Review formula-produced race predictions.

    The formulas stay authoritative; this returns adjustments in seconds plus
    the reasoning. Go applies them, bounds them, and keeps the base number
    alongside so the two are always comparable.
    """
    try:
        result = providers.call(
            ai=req.ai, route="prediction",
            system=prompts.PREDICTION_SYSTEM,
            prompt=(
                "Review these predictions against the course and this "
                "athlete's training.\n\n" + json.dumps(req.brief, indent=2)
            ),
            schema=prompts.PREDICTION_SCHEMA,
            max_tokens=BUDGET_PREDICTION,
        )
    except Exception as e:  # noqa: BLE001 — Go keeps the unadjusted prediction
        raise HTTPException(503, f"prediction unavailable: {e}") from e

    return {
        **result.data,
        **providers.meta(result),
    }


class BlockRequest(BaseModel):
    # The attempts to make (provider, model, key), from the Go API.
    ai: dict[str, Any] | None = None
    brief: dict[str, Any]


@app.post("/block")
def block(req: BlockRequest) -> dict[str, Any]:
    """Design a training block.

    Returns the arc — phases, weekly hours, recovery placement, taper — not
    sessions. Go validates the ramp and taper afterwards and flags anything
    questionable rather than rejecting it.
    """
    try:
        result = providers.call(
            ai=req.ai, route="block",
            system=prompts.BLOCK_SYSTEM,
            prompt=(
                "Design the training block.\n\n" + json.dumps(req.brief, indent=2)
            ),
            schema=prompts.BLOCK_SCHEMA,
            max_tokens=BUDGET_BLOCK,
        )
    except Exception as e:  # noqa: BLE001 — Go falls back to BuildBlock
        raise HTTPException(503, f"block design unavailable: {e}") from e

    return {
        **result.data,
        **providers.meta(result),
    }


class WeekRequest(BaseModel):
    # The attempts to make (provider, model, key), from the Go API.
    ai: dict[str, Any] | None = None
    brief: dict[str, Any]


@app.post("/week")
def week(req: WeekRequest) -> dict[str, Any]:
    """Generate one week of sessions.

    Handles both cases: a week inside a block working toward an event, and a
    maintenance week for someone with nothing on the calendar. The brief says
    which, and the system prompt treats them differently — maintenance is not
    a small build.
    """
    # Only the rules this athlete's situation calls for; see WEEK_SECTIONS.
    system, rules = prompts.week_system(req.brief)
    log.info("week prompt: %d sections (%s)", len(rules), ", ".join(rules))
    try:
        result = providers.call(
            ai=req.ai, route="week",
            system=system,
            prompt="Write this week.\n\n" + json.dumps(req.brief, indent=2),
            schema=prompts.WEEK_SCHEMA,
            max_tokens=week_budget(req.brief),
        )
    except Exception as e:  # noqa: BLE001 — Go falls back to its own generator
        raise HTTPException(503, f"week generation unavailable: {e}") from e

    return {
        **result.data,
        **providers.meta(result),
        # Which rule sections were sent, so a surprising week can be traced
        # to a rule that was (or was not) in the prompt.
        "prompt_rules": rules,
    }


class BriefRequest(BaseModel):
    ai: dict[str, Any] | None = None
    brief: dict[str, Any]


@app.post("/choose")
def choose(req: BriefRequest) -> dict[str, Any]:
    """Pick what each session is made of, from the options that fit it."""
    n = len(req.brief.get("sessions") or [])
    return _split_call("week", split.CHOOSE_SYSTEM, split.choose_schema(req.brief),
                       "Choose for these sessions.", req, 300 + 120 * n)


@app.post("/repick")
def repick(req: BriefRequest) -> dict[str, Any]:
    """Pick what a message changes inside some sessions."""
    n = len(req.brief.get("sessions") or [])
    return _split_call("chat", split.REPICK_SYSTEM, split.choose_schema(req.brief),
                       "Pick what this message changes.", req, 200 + 80 * n)


@app.post("/write")
def write(req: BriefRequest) -> dict[str, Any]:
    """Write up sessions whose day, sport, length and intensity are fixed."""
    n = len(req.brief.get("sessions") or [])
    return _split_call("week", split.WRITE_SYSTEM, split.WRITE_SCHEMA,
                       "Write up these sessions.", req, 600 + 350 * n)


@app.post("/adjust")
def adjust(req: BriefRequest) -> dict[str, Any]:
    """Read the athlete's message as changes to the week."""
    return _split_call("chat", split.ADJUST_SYSTEM, split.adjust_schema(req.brief),
                       "Turn this message into changes.", req, 900)


class AdjustTurnRequest(BriefRequest):
    # The conversation after the message itself: the model's turns, and what
    # its tools answered.
    messages: list[dict[str, Any]] = []


@app.post("/adjust_turn")
def adjust_turn(req: AdjustTurnRequest) -> dict[str, Any]:
    """One turn of reading the message with tools. Go carries the calls out."""
    ask = "Turn this message into changes.\n\n" + json.dumps(req.brief, ensure_ascii=False)
    try:
        result = providers.call_turn(
            "chat", ai=req.ai, system=split.ADJUST_TOOLS_SYSTEM,
            messages=[{"role": "user", "content": ask}, *req.messages],
            tools=split.adjust_tools(req.brief), max_tokens=900,
        )
    except Exception as e:  # noqa: BLE001 — Go reads it the one-call way
        raise HTTPException(503, f"split planner unavailable: {e}") from e
    return {**result.data, **providers.meta(result)}


def _split_call(route: str, system: str, schema: dict[str, Any], ask: str,
                req: BriefRequest, max_tokens: int) -> dict[str, Any]:
    try:
        result = providers.call(
            ai=req.ai, route=route, system=system, schema=schema,
            prompt=ask + "\n\n" + json.dumps(req.brief, ensure_ascii=False),
            max_tokens=max_tokens,
        )
    except Exception as e:  # noqa: BLE001 — Go keeps its own structure and text
        raise HTTPException(503, f"split planner unavailable: {e}") from e
    return {**result.data, **providers.meta(result)}


class RevisionRequest(BaseModel):
    # The attempts to make (provider, model, key), from the Go API.
    ai: dict[str, Any] | None = None
    brief: dict[str, Any]


@app.post("/revision")
def revision(req: RevisionRequest) -> dict[str, Any]:
    """Decide whether the remaining weeks of a plan should change.

    Runs weekly after the assessment. The expected answer most weeks is "no
    change" — the prompt is explicit about that, because a plan rewritten every
    Sunday is not a plan.
    """
    try:
        result = providers.call(
            ai=req.ai, route="revision",
            system=prompts.REVISION_SYSTEM,
            prompt=(
                "Review this plan against what has actually happened.\n\n"
                + json.dumps(req.brief, indent=2)
            ),
            schema=prompts.REVISION_SCHEMA,
            max_tokens=BUDGET_REVISION,
        )
    except Exception as e:  # noqa: BLE001 — Go leaves the plan as written
        raise HTTPException(503, f"revision unavailable: {e}") from e

    return {
        **result.data,
        **providers.meta(result),
    }
