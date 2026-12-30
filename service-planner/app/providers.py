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
from dataclasses import dataclass, field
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
    # The model's text as it came back, before parsing.
    raw: str = ""
    # What was asked and every attempt at it, for the API to store (see call()).
    log: dict[str, Any] | None = field(default=None, repr=False)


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


class ModelFailure(RuntimeError):
    """A reply that cannot be used, carrying what did come back."""

    def __init__(self, message: str, *, raw: str = "",
                 input_tokens: int = 0, output_tokens: int = 0) -> None:
        super().__init__(message)
        self.raw = raw
        self.input_tokens = input_tokens
        self.output_tokens = output_tokens


class CallFailed(RuntimeError):
    """Every attempt failed. `log` is the same record a success returns."""

    def __init__(self, message: str, log: dict[str, Any]) -> None:
        super().__init__(message)
        self.log = log


def parse_reply(text: str, input_tokens: int, output_tokens: int) -> dict[str, Any]:
    """The reply as JSON; a reply that is not JSON keeps its text in the error."""
    try:
        return json.loads(text)
    except ValueError as e:
        raise ModelFailure(f"reply is not valid JSON: {e}", raw=text,
                           input_tokens=input_tokens, output_tokens=output_tokens) from e


class TruncatedResponse(ModelFailure):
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
    kind: str                 # anthropic | google | openai_compatible | ollama
    model: str
    api_key: str = ""
    base_url: str = ""
    effort: str = ""
    # Anthropic's server-side refusal fallback: "" or "default" (the API
    # picks by refusal category), "off", or a model id.
    fallback: str = ""
    # model-hub, for an Ollama attempt that goes through its GPU queue:
    # {"url", "token", "priority"}. Empty: call the model server directly.
    hub: dict[str, str] | None = None
    # The route being served, set by call(): model-hub logs it as the job kind.
    route: str = ""

    @classmethod
    def parse(cls, raw: dict[str, Any]) -> "Spec":
        kind = str(raw.get("kind", ""))
        model = str(raw.get("model", ""))
        if kind not in KINDS or not model:
            raise ValueError("an attempt needs a known kind and a model")
        return cls(kind=kind, model=model, api_key=str(raw.get("api_key") or ""),
                   base_url=str(raw.get("base_url") or ""),
                   effort=str(raw.get("effort") or ""),
                   fallback=str(raw.get("fallback") or ""),
                   hub=_hub(raw.get("hub")))

    def __repr__(self) -> str:  # never print the key
        return f"Spec({self.kind}/{self.model}, effort={self.effort or '-'})"


def _hub(raw: Any) -> dict[str, str] | None:
    if not isinstance(raw, dict) or not raw.get("url") or not raw.get("token"):
        return None
    priority = str(raw.get("priority") or "bulk")
    if priority not in ("interactive", "bulk"):
        priority = "bulk"
    return {"url": str(raw["url"]).rstrip("/"), "token": str(raw["token"]), "priority": priority}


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
                f"(used {resp.usage.output_tokens} output tokens)",
                raw="".join(b.text for b in resp.content if getattr(b, "type", "") == "text"),
                input_tokens=resp.usage.input_tokens, output_tokens=resp.usage.output_tokens)

        # The last text block: after a fallback, earlier blocks belong to the
        # model that declined.
        texts = [b.text for b in resp.content if getattr(b, "type", "") == "text"]
        text = texts[-1] if texts else ""
        if not text:
            raise RuntimeError("empty response from model")

        served = getattr(resp, "model", None)
        served = served if isinstance(served, str) and served else model
        return ModelResult(
            data=parse_reply(text, resp.usage.input_tokens, resp.usage.output_tokens),
            raw=text, provider=self.name, model=served,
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
            data=parse_reply(resp.text, in_tok, out_tok), raw=resp.text, provider=self.name, model=model,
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
        in_tok = usage.prompt_tokens if usage else 0
        out_tok = usage.completion_tokens if usage else 0
        return ModelResult(
            data=parse_reply(text, in_tok, out_tok), raw=text, provider=self.name, model=model,
            input_tokens=in_tok, output_tokens=out_tok,
            latency_ms=int((time.time() - started) * 1000),
        )


def ollama_context(system: str, prompt: str, max_tokens: int) -> int:
    """The context window to ask Ollama for: the prompt plus the output budget.

    Ollama loads a model with a small window (4096 tokens by default) and its
    OpenAI-compatible endpoint can't change it, so a week prompt fails with
    "the prompt is longer than the context length". Three characters a token
    overestimates English and JSON a little, which is the safe side. Rounded
    up to 4096 so nearby requests share a size and Ollama needn't reload, and
    never under OLLAMA_MIN_CONTEXT: reading a message and writing the sessions
    it changed are two small calls in a row, and a reload between them takes
    longer than both.
    """
    need = (len(system) + len(prompt)) // 3 + max_tokens + 512
    return min(max(-(-need // 4096) * 4096, OLLAMA_MIN_CONTEXT), OLLAMA_MAX_CONTEXT)


OLLAMA_MIN_CONTEXT = 16384
OLLAMA_MAX_CONTEXT = 65536
# Room for thinking, on top of a call's own budget. Ollama counts thinking as
# output, so a small budget (900 tokens to read a message) would be spent
# before the answer began.
OLLAMA_THINKING_TOKENS = 6000


def ollama_thinks(effort: str) -> bool:
    return bool(effort) and effort != "none"


class OllamaProvider:
    """A model on Ollama, through its native chat endpoint.

    Unlike its OpenAI-compatible endpoint, the native one takes a context
    size per request, and thinking can be turned off: qwen3.5 thinks by
    default, and its thinking shares the output budget. `effort` set to
    anything but "none" lets the model think.
    """

    name = "ollama"

    # How long a call may wait in model-hub's queue and run, all told. Go
    # gives the whole request 12 minutes; past this the request is withdrawn
    # and the app writes the week with its built-in planner.
    HUB_DEADLINE_S = 600

    def __init__(self, post: Callable[..., Any] | None = None,
                 clock: Callable[[], float] = time.monotonic) -> None:
        self._post = post  # injected by tests: (method, url, body) -> reply
        self._clock = clock

    def _http(self, method: str, url: str, body: dict[str, Any] | None, token: str,
              timeout: float = 600) -> dict[str, Any]:
        if self._post is not None:
            return self._post(method, url, body)
        import urllib.error
        import urllib.request

        headers = {"Content-Type": "application/json"}
        if token:
            headers["Authorization"] = f"Bearer {token}"
        data = json.dumps(body).encode() if body is not None else None
        req = urllib.request.Request(url, data=data, headers=headers, method=method)
        try:
            with urllib.request.urlopen(req, timeout=timeout) as resp:
                raw = resp.read()
                return json.loads(raw) if raw else {}
        except urllib.error.HTTPError as e:
            detail = e.read().decode(errors="replace")[:300]
            raise RuntimeError(f"{'model-hub' if '/api/requests' in url else 'ollama'} "
                               f"{e.code}: {detail}") from None

    def _direct(self, base: str, body: dict[str, Any], api_key: str) -> dict[str, Any]:
        return self._http("POST", f"{base}/api/chat", body, api_key)

    def _queued(self, hub: dict[str, str], route: str, body: dict[str, Any]) -> dict[str, Any]:
        """Run the call through model-hub's queue and wait for its result.

        model-hub runs one call at a time on the GPU, so this can wait behind
        other apps' work, or, for a big model in the day, until its nightly
        window. Past HUB_DEADLINE_S the request is withdrawn.
        """
        url, token = hub["url"], hub["token"]
        kind = route if route and route.replace("_", "").isalnum() else "plan"
        req = self._http("POST", f"{url}/api/requests", {
            "model": body["model"], "endpoint": "chat", "priority": hub["priority"],
            "kind": kind.lower(), "ref": f"workout-tracker:{kind.lower()}", "body": body,
        }, token, timeout=30)
        rid = req.get("id")
        if not rid:
            raise RuntimeError("model-hub: no request id")
        deadline = self._clock() + self.HUB_DEADLINE_S
        state = req
        while state.get("state") in ("queued", "running", None):
            left = deadline - self._clock()
            held = state.get("held")
            # Held for tonight, with somebody waiting: the answer is the same
            # now as in ten minutes, so the app can fall back at once.
            if left <= 0 or (held == "big_model_window" and hub["priority"] == "interactive"):
                try:
                    self._http("DELETE", f"{url}/api/requests/{rid}", None, token, timeout=10)
                except RuntimeError:
                    pass  # it started meanwhile; its result is simply not collected
                raise RuntimeError("model-hub: not done in time"
                                   + (f" (held: {held})" if held else ""))
            wait = int(min(60, max(1, left)))
            state = self._http("GET", f"{url}/api/requests/{rid}?wait={wait}", None, token,
                               timeout=wait + 15)
        if state.get("state") != "done":
            raise RuntimeError(f"model-hub: {state.get('state')}: {state.get('error') or 'no reason'}")
        if state.get("result_gone") or not isinstance(state.get("result"), dict):
            raise RuntimeError("model-hub: result gone")
        return state["result"]

    def _send(self, spec: Spec, body: dict[str, Any]) -> dict[str, Any]:
        """One chat call, through model-hub when the attempt names it."""
        base = (spec.base_url or "http://localhost:11434").rstrip("/")
        base = base.removesuffix("/v1")

        def send() -> dict[str, Any]:
            if spec.hub:
                return self._queued(spec.hub, spec.route, body)
            return self._direct(base, body, spec.api_key)
        try:
            return send()
        except RuntimeError as e:
            # A model with no thinking mode refuses the flag, even false.
            if "think" not in str(e):
                raise
            del body["think"]
            return send()

    def turn(self, *, system: str, messages: list[dict[str, Any]], tools: list[dict[str, Any]],
             max_tokens: int, spec: Spec) -> ModelResult:
        """One turn of a conversation with tools: what it says, and what it calls."""
        text = json.dumps([messages, tools], ensure_ascii=False)
        if ollama_thinks(spec.effort):
            max_tokens += OLLAMA_THINKING_TOKENS
        body: dict[str, Any] = {
            "model": spec.model,
            "messages": [{"role": "system", "content": system}, *messages],
            "tools": tools,
            "stream": False,
            "think": ollama_thinks(spec.effort),
            "options": {"num_ctx": ollama_context(system, text, max_tokens),
                        "num_predict": max_tokens},
        }
        started = time.time()
        resp = self._send(spec, body)
        said = resp.get("message") or {}
        data = {"content": said.get("content") or "", "tool_calls": said.get("tool_calls") or []}
        in_tok = int(resp.get("prompt_eval_count") or 0)
        out_tok = int(resp.get("eval_count") or 0)
        raw = json.dumps(data, ensure_ascii=False)
        if resp.get("done_reason") == "length":
            raise TruncatedResponse(
                f"response hit the {max_tokens}-token limit and was truncated",
                raw=raw, input_tokens=in_tok, output_tokens=out_tok)
        return ModelResult(
            data=data, raw=raw, provider=self.name, model=spec.model,
            input_tokens=in_tok, output_tokens=out_tok,
            latency_ms=int((time.time() - started) * 1000),
        )

    def generate(
        self, *, system: str, prompt: str, schema: dict[str, Any],
        model: str, effort: str = "", max_tokens: int = 8000,
        fallback: str = "", spec: Spec | None = None,
    ) -> ModelResult:
        assert spec is not None
        if ollama_thinks(effort):
            max_tokens += OLLAMA_THINKING_TOKENS
        body: dict[str, Any] = {
            "model": model,
            "messages": [{"role": "system", "content": system}, {"role": "user", "content": prompt}],
            "format": sanitise_schema(schema),
            "stream": False,
            "think": ollama_thinks(effort),
            "options": {"num_ctx": ollama_context(system, prompt, max_tokens),
                        "num_predict": max_tokens},
        }
        started = time.time()
        resp = self._send(spec, body)
        text = (resp.get("message") or {}).get("content") or ""
        in_tok = int(resp.get("prompt_eval_count") or 0)
        out_tok = int(resp.get("eval_count") or 0)
        if resp.get("done_reason") == "length":
            raise TruncatedResponse(
                f"response hit the {max_tokens}-token limit and was truncated",
                raw=text, input_tokens=in_tok, output_tokens=out_tok)
        if not text:
            raise RuntimeError("empty response from model")
        return ModelResult(
            data=parse_reply(text, in_tok, out_tok), raw=text, provider=self.name, model=model,
            input_tokens=in_tok, output_tokens=out_tok,
            latency_ms=int((time.time() - started) * 1000),
        )


PROVIDERS: dict[str, Any] = {
    "anthropic": AnthropicProvider(),
    "google": GeminiProvider(),
    "openai_compatible": OpenAICompatibleProvider(),
    "ollama": OllamaProvider(),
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
    """Run the attempts in order: the route's provider, then its backup.

    The result's `log` (or CallFailed's) holds the prompt and every attempt,
    failed ones included. It goes back to the API, which stores it; nothing is
    kept here. It never holds a key: only the fields named below.
    """
    attempts = parse_attempts(ai)
    errors: list[str] = []
    tried: list[dict[str, Any]] = []
    record = {"system": system, "prompt": prompt,
              "schema": json.dumps(schema, ensure_ascii=False), "attempts": tried}

    def note(spec: Spec, budget: int, started: float, **more: Any) -> None:
        tried.append({"provider": spec.kind, "model": spec.model, "effort": spec.effort,
                      "max_tokens": budget,
                      "latency_ms": int((time.time() - started) * 1000)} | more)

    for spec in attempts:
        spec.route = route
        provider = PROVIDERS[spec.kind]
        budget = max_tokens
        for attempt in range(2):
            started = time.time()
            try:
                result = provider.generate(
                    system=system, prompt=prompt, schema=schema, model=spec.model,
                    effort=spec.effort, max_tokens=budget, fallback=spec.fallback, spec=spec,
                )
                note(spec, budget, started, ok=True, model=result.model, response=result.raw,
                     input_tokens=result.input_tokens, output_tokens=result.output_tokens)
                result.log = record
                return result
            except TruncatedResponse as e:
                note(spec, budget, started, ok=False, error=str(e), response=e.raw,
                     input_tokens=e.input_tokens, output_tokens=e.output_tokens)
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
                note(spec, budget, started, ok=False,
                     error=f"{type(e).__name__}: {str(e)[:300]}",
                     response=getattr(e, "raw", ""),
                     input_tokens=getattr(e, "input_tokens", 0),
                     output_tokens=getattr(e, "output_tokens", 0))
                errors.append(f"{spec.kind}/{spec.model}: {type(e).__name__}: {str(e)[:300]}")
                break
    raise CallFailed("; ".join(errors), record)


def call_turn(route: str, *, system: str, messages: list[dict[str, Any]],
              tools: list[dict[str, Any]], max_tokens: int,
              ai: dict[str, Any] | None = None) -> ModelResult:
    """One turn with tools, by the route's own provider.

    Only a local model does this. There is no backup: half a conversation is no
    use to another model, so the API asks again the one-call way instead.
    """
    spec = parse_attempts(ai)[0]
    spec.route = route
    if spec.kind != "ollama":
        raise NotConfigured(f"reading with tools needs a local model, not {spec.kind}")
    started = time.time()
    tried = {"provider": spec.kind, "model": spec.model, "effort": spec.effort,
             "max_tokens": max_tokens}
    record = {"system": system, "prompt": json.dumps(messages, ensure_ascii=False),
              "schema": json.dumps(tools, ensure_ascii=False), "attempts": [tried]}
    try:
        result = PROVIDERS[spec.kind].turn(system=system, messages=messages, tools=tools,
                                           max_tokens=max_tokens, spec=spec)
    except Exception as e:  # noqa: BLE001 - logged, then reported
        error = f"{type(e).__name__}: {str(e)[:300]}"
        tried |= {"ok": False, "error": error, "response": getattr(e, "raw", ""),
                  "latency_ms": int((time.time() - started) * 1000)}
        raise CallFailed(f"{spec.kind}/{spec.model}: {error}", record) from e
    tried |= {"ok": True, "response": result.raw, "input_tokens": result.input_tokens,
              "output_tokens": result.output_tokens, "latency_ms": result.latency_ms}
    result.log = record
    return result


def meta(result: ModelResult) -> dict[str, Any]:
    """What every route reports beside its data, for Go's accounting."""
    return {
        "provider": result.provider, "model": result.model,
        "input_tokens": result.input_tokens, "output_tokens": result.output_tokens,
        "cost_usd": result.cost_usd, "latency_ms": result.latency_ms,
        "stubbed": False,
        # For the API's call log; it takes this off before using the answer.
        **({"call_log": result.log} if result.log else {}),
    }
