"""Model providers behind one interface.

Each provider takes a prompt plus a JSON schema and returns schema-valid JSON.
Keeping that contract identical across providers is what makes the choice a
setting rather than a rewrite, and it means Go can validate every response the
same way regardless of who produced it.

This service holds no configuration and no keys. The Go API owns the AI
settings (providers, models, keys, spend limits) and sends, with every
request, the ordered list of attempts to make: provider kind, model, effort,
key. A key lives here only for the duration of a call (and in a small client
cache keyed by its hash), never on disk and never in a log.

Nothing here decides anything about training. The service passes computed
numbers to a model and asks for judgment; the arithmetic stays in Go.
"""

from __future__ import annotations

import hashlib
import json
import logging
import time
from collections import OrderedDict
from dataclasses import dataclass
from typing import Any, Callable

log = logging.getLogger(__name__)


@dataclass
class ModelResult:
    data: dict[str, Any]
    provider: str
    model: str
    input_tokens: int = 0
    output_tokens: int = 0
    cost_usd: float = 0.0
    latency_ms: int = 0
    stubbed: bool = False


# Indicative rates per million tokens, reported back for display. Go computes
# the cost it accounts against spend limits itself.
PRICING = {
    "claude-fable-5-2": (8.00, 40.00),
    "claude-opus-5-5": (4.00, 20.00),
    "claude-opus-5": (5.00, 25.00),
    "claude-sonnet-5-5": (2.00, 10.00),
    "claude-sonnet-5": (2.00, 10.00),
    "claude-haiku-5-5": (0.10, 0.50),
    "claude-haiku-4-5": (1.00, 5.00),
}


def price(model: str, in_tok: int, out_tok: int) -> float:
    rates = PRICING.get(model)
    if not rates:
        return 0.0
    return round(in_tok / 1e6 * rates[0] + out_tok / 1e6 * rates[1], 6)


class TruncatedResponse(RuntimeError):
    """The model ran out of output budget mid-structure.

    Distinct from other failures because it is recoverable: the same request
    with a larger budget usually succeeds, and retrying is far better than
    dropping to the deterministic fallback.
    """


class NotConfigured(RuntimeError):
    """The request carried no usable attempt (no provider set up in the app)."""


@dataclass
class Spec:
    """One attempt, as the Go API sends it."""
    kind: str                 # anthropic | google | openai_compatible
    model: str
    api_key: str = ""
    base_url: str = ""
    effort: str = ""
    # Anthropic's server-side refusal fallback: "" or "default" (the API
    # picks by refusal category), "off", or a model id.
    fallback: str = ""

    @classmethod
    def parse(cls, raw: dict[str, Any]) -> "Spec":
        kind = str(raw.get("kind", ""))
        model = str(raw.get("model", ""))
        if kind not in KINDS or not model:
            raise ValueError("an attempt needs a known kind and a model")
        return cls(kind=kind, model=model, api_key=str(raw.get("api_key") or ""),
                   base_url=str(raw.get("base_url") or ""),
                   effort=str(raw.get("effort") or ""),
                   fallback=str(raw.get("fallback") or ""))

    def __repr__(self) -> str:  # never print the key
        return f"Spec({self.kind}/{self.model}, effort={self.effort or '-'})"


# JSON Schema keywords that structured outputs reject.
#
# A schema carrying one of these fails the whole request with a 400, and the
# app falls back to its deterministic stub, which looks like a working app
# producing poor output rather than an error. That is exactly how this was
# found in production: every Opus call had been failing for hours behind a
# plausible-looking fallback.
UNSUPPORTED_SCHEMA_KEYS = frozenset({
    "maxItems", "minItems", "uniqueItems",
    "maxLength", "minLength", "pattern",
    "maximum", "minimum", "exclusiveMaximum", "exclusiveMinimum",
    "multipleOf", "maxProperties", "minProperties",
    "default", "examples", "$schema", "$id",
})


def sanitise_schema(schema: dict[str, Any]) -> dict[str, Any]:
    """Remove keywords structured outputs do not accept.

    Constraints belong in `description` instead, where the model still reads
    them and no request is rejected for carrying them.
    """
    def clean(node: Any) -> Any:
        if isinstance(node, dict):
            return {k: clean(v) for k, v in node.items() if k not in UNSUPPORTED_SCHEMA_KEYS}
        if isinstance(node, list):
            return [clean(v) for v in node]
        return node

    return clean(schema)


class _ClientCache:
    """A few SDK clients, keyed by a hash of (kind, key, base URL).

    Building a client per call would throw away connection pooling; keeping
    them forever would keep a rotated key in memory. A small LRU is enough for
    a handful of providers.
    """

    def __init__(self, size: int = 8) -> None:
        self.size = size
        self.items: OrderedDict[str, Any] = OrderedDict()

    def get(self, spec: Spec, build: Callable[[], Any]) -> Any:
        h = hashlib.sha256(f"{spec.kind}\0{spec.api_key}\0{spec.base_url}".encode()).hexdigest()
        if h in self.items:
            self.items.move_to_end(h)
            return self.items[h]
        client = build()
        self.items[h] = client
        if len(self.items) > self.size:
            self.items.popitem(last=False)
        return client


_clients = _ClientCache()

# Models that take Anthropic's server-side refusal fallback.
FALLBACK_MODELS = frozenset({
    "claude-fable-5-2", "claude-fable-5-1", "claude-opus-5-5", "claude-opus-5", "claude-sonnet-5-5",
})
FALLBACK_BETA = "server-side-fallback-2026-07-01"


class AnthropicProvider:
    name = "anthropic"

    def __init__(self, client: Any = None) -> None:
        self._client = client  # injected by tests

    def _get(self, spec: Spec | None):
        if self._client is not None:
            return self._client
        import anthropic

        assert spec is not None
        return _clients.get(spec, lambda: anthropic.Anthropic(
            api_key=spec.api_key, base_url=spec.base_url or None))

    def generate(
        self, *, system: str, prompt: str, schema: dict[str, Any],
        model: str = "claude-sonnet-5-5", effort: str = "high",
        max_tokens: int = 8000, fallback: str = "", spec: Spec | None = None,
    ) -> ModelResult:
        client = self._get(spec)
        started = time.time()

        params: dict[str, Any] = dict(
            model=model,
            max_tokens=max_tokens,
            system=system,
            messages=[{"role": "user", "content": prompt}],
            # output_config.format makes the model emit schema-valid JSON
            # rather than prose to parse. Thinking is adaptive by default on
            # the current models; effort controls how much of it happens
            # (set explicitly: the default differs between models).
            output_config={
                **({"effort": effort} if effort else {}),
                "format": {"type": "json_schema", "schema": sanitise_schema(schema)},
            },
        )
        # Streamed, and not optionally: the SDK refuses a non-streaming
        # request whose budget implies it could run past ten minutes, which
        # the onboarding budget does. get_final_message() waits for the whole
        # response, so nothing downstream cares that it was streamed.
        if model in FALLBACK_MODELS and fallback != "off":
            # On a safety decline the API re-runs the request on a fallback
            # model inside the same call, instead of the user getting nothing.
            fb: Any = "default" if fallback in ("", "default") else [{"model": fallback}]
            stream = client.beta.messages.stream(betas=[FALLBACK_BETA], fallbacks=fb, **params)
        else:
            stream = client.messages.stream(**params)
        with stream as s:
            resp = s.get_final_message()

        # A refusal returns HTTP 200 with no usable content, so check
        # stop_reason before reading it (with fallbacks on, this means the
        # whole chain declined).
        if resp.stop_reason == "refusal":
            detail = getattr(resp, "stop_details", None)
            raise RuntimeError(
                f"model declined the request ({getattr(detail, 'category', None) or 'unknown'})")

        # A truncated response is worse than none: the JSON is cut
        # mid-structure, so fields are missing and prose ends mid-sentence.
        # Typed so `call` can retry with a larger budget.
        if resp.stop_reason == "max_tokens":
            raise TruncatedResponse(
                f"response hit the {max_tokens}-token limit and was truncated "
                f"(used {resp.usage.output_tokens} output tokens)")

        # The last text block: after a fallback, earlier blocks belong to the
        # model that declined.
        texts = [b.text for b in resp.content if getattr(b, "type", "") == "text"]
        text = texts[-1] if texts else ""
        if not text:
            raise RuntimeError("empty response from model")

        served = getattr(resp, "model", None)
        served = served if isinstance(served, str) and served else model
        return ModelResult(
            data=json.loads(text),
            provider=self.name, model=served,
            input_tokens=resp.usage.input_tokens,
            output_tokens=resp.usage.output_tokens,
            cost_usd=price(served, resp.usage.input_tokens, resp.usage.output_tokens),
            latency_ms=int((time.time() - started) * 1000),
        )


class GeminiProvider:
    name = "google"

    def generate(
        self, *, system: str, prompt: str, schema: dict[str, Any],
        model: str, effort: str = "", max_tokens: int = 8000,
        fallback: str = "", spec: Spec | None = None,
    ) -> ModelResult:
        from google import genai
        from google.genai import types

        assert spec is not None
        client = _clients.get(spec, lambda: genai.Client(api_key=spec.api_key))
        started = time.time()
        resp = client.models.generate_content(
            model=model,
            contents=prompt,
            config=types.GenerateContentConfig(
                system_instruction=system,
                response_mime_type="application/json",
                response_schema=_gemini_schema(schema),
                max_output_tokens=max_tokens,
            ),
        )
        if not resp.text:
            raise RuntimeError("empty response from model")
        usage = getattr(resp, "usage_metadata", None)
        in_tok = getattr(usage, "prompt_token_count", 0) or 0
        out_tok = getattr(usage, "candidates_token_count", 0) or 0
        return ModelResult(
            data=json.loads(resp.text), provider=self.name, model=model,
            input_tokens=in_tok, output_tokens=out_tok,
            latency_ms=int((time.time() - started) * 1000),
        )


def _gemini_schema(schema: dict[str, Any]) -> dict[str, Any]:
    """Gemini rejects some JSON Schema keywords the others accept."""
    drop = ({"additionalProperties", "definitions", "$defs", "format"} | UNSUPPORTED_SCHEMA_KEYS)

    def clean(node: Any) -> Any:
        if isinstance(node, dict):
            return {k: clean(v) for k, v in node.items() if k not in drop}
        if isinstance(node, list):
            return [clean(v) for v in node]
        return node

    return clean(schema)


class OpenAICompatibleProvider:
    """OpenAI, or any server speaking its API (a local model, for one)."""

    name = "openai_compatible"

    def generate(
        self, *, system: str, prompt: str, schema: dict[str, Any],
        model: str, effort: str = "", max_tokens: int = 8000,
        fallback: str = "", spec: Spec | None = None,
    ) -> ModelResult:
        from openai import OpenAI

        assert spec is not None
        client = _clients.get(spec, lambda: OpenAI(
            api_key=spec.api_key or "not-needed", base_url=spec.base_url or None))
        started = time.time()
        resp = client.chat.completions.create(
            model=model,
            messages=[{"role": "system", "content": system}, {"role": "user", "content": prompt}],
            response_format={"type": "json_schema", "json_schema": {
                "name": "response", "strict": True, "schema": sanitise_schema(schema)}},
            max_completion_tokens=max_tokens,
        )
        text = resp.choices[0].message.content
        if not text:
            raise RuntimeError("empty response from model")
        usage = resp.usage
        return ModelResult(
            data=json.loads(text), provider=self.name, model=model,
            input_tokens=usage.prompt_tokens if usage else 0,
            output_tokens=usage.completion_tokens if usage else 0,
            latency_ms=int((time.time() - started) * 1000),
        )


PROVIDERS: dict[str, Any] = {
    "anthropic": AnthropicProvider(),
    "google": GeminiProvider(),
    "openai_compatible": OpenAICompatibleProvider(),
}
KINDS = frozenset(PROVIDERS)

# How far a retry may raise the budget after a truncation. Doubling clears a
# response that came up just short; a route that truncates at twice its
# budget has a prompt problem, not a budget problem.
TRUNCATION_RETRY_MULTIPLE = 2
MAX_OUTPUT_TOKENS = 64000


def parse_attempts(ai: dict[str, Any] | None) -> list[Spec]:
    if not ai:
        raise NotConfigured("no AI provider is configured for this route")
    raw = ai.get("attempts") or []
    if not isinstance(raw, list) or not raw:
        raise NotConfigured("no AI provider is configured for this route")
    return [Spec.parse(a) for a in raw[:3]]


def call(route: str, *, system: str, prompt: str, schema: dict[str, Any],
         max_tokens: int = 8000, ai: dict[str, Any] | None = None) -> ModelResult:
    """Run the attempts in order: the route's provider, then its backup."""
    attempts = parse_attempts(ai)
    errors: list[str] = []
    for spec in attempts:
        provider = PROVIDERS[spec.kind]
        budget = max_tokens
        for attempt in range(2):
            try:
                return provider.generate(
                    system=system, prompt=prompt, schema=schema, model=spec.model,
                    effort=spec.effort, max_tokens=budget, fallback=spec.fallback, spec=spec,
                )
            except TruncatedResponse as e:
                if attempt == 0:
                    budget = min(max_tokens * TRUNCATION_RETRY_MULTIPLE, MAX_OUTPUT_TOKENS)
                    log.warning("%s: %s truncated; retrying at %d tokens", route, spec, budget)
                    continue
                errors.append(f"{spec.kind}/{spec.model}: {e}")
                break
            except Exception as e:  # noqa: BLE001 - try the backup, then report
                # The type and message only: an SDK error can echo request
                # details, never the key, but keep the log lean anyway.
                log.warning("%s: %s failed: %s", route, spec, type(e).__name__)
                errors.append(f"{spec.kind}/{spec.model}: {type(e).__name__}: {str(e)[:300]}")
                break
    raise RuntimeError("; ".join(errors))


def meta(result: ModelResult) -> dict[str, Any]:
    """What every route reports beside its data, for Go's accounting."""
    return {
        "provider": result.provider, "model": result.model,
        "input_tokens": result.input_tokens, "output_tokens": result.output_tokens,
        "cost_usd": result.cost_usd, "latency_ms": result.latency_ms,
        "stubbed": False,
    }
