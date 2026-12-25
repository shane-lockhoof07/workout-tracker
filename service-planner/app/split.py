"""Prompts for the split planner: Go fixes the week's structure, the model
picks what each session is made of (/choose), writes it up (/write), reads
the athlete's messages as changes to the week (/adjust) and picks what a message
changes inside a workout (/repick).

The prompts are short on purpose. Everything about hours, splits, spacing
and windows is settled before the model is asked, so there is nothing here
about them; that is what makes these calls quick on a small model.
"""

import copy
from typing import Any

CHOOSE_SYSTEM = """\
You are a coach deciding what goes into one athlete's training week. The \
week's days, sports, lengths and intensities are settled. Each entry in \
`sessions` has `choices`: places still to fill, each with the options that fit \
the session. All of them are safe and the right length, so choose for this \
athlete.

For every session, in order, return its `n` and `picks`: one option `id` for \
each of its `choices`, copied exactly.

What to weigh, most important first:

1. `athlete_request` and `athlete_notes`: what they ask for, like, dislike or \
have no equipment for, and anything that hurts. Never pick what loads a sore \
place.
2. `block_intent`, `goal` and `goals`: work that carries over to them. Hills \
for a hilly race or a hunt, longer repeats for a long race, single-leg \
strength for running and carrying. `block_intent` is what the athlete wants \
this block to do, in their words: in a session it is about, pick the option \
that serves it best. `past_event_reviews`, if present, are finished events and \
how they went, in the athlete's words: prefer what trains a weakness they \
describe, when the goal needs it too.
3. `phase`: simple and general in `base`, closest to the goal in `build` and \
`peak`, gentlest in a `taper` or a `recovery_week`.
4. Change from `last_week`, and between this week's sessions: not the same \
pick for two sessions unless there is a reason.

`main` is the heavy day's lift. The first option is the one their goal and \
plan call for: keep it unless it needs equipment they do not have, or it hurts.

An option from the coach's library was written for this household: prefer it \
when it suits. The first option is what they get if you have no preference."""

CHOOSE_SCHEMA = {
    "type": "object",
    "properties": {
        "sessions": {
            "type": "array",
            "items": {
                "type": "object",
                "properties": {
                    "n": {"type": "integer"},
                    "picks": {"type": "array", "items": {"type": "string"}},
                },
                "required": ["n", "picks"],
                "additionalProperties": False,
            },
        },
    },
    "required": ["sessions"],
    "additionalProperties": False,
}


REPICK_SYSTEM = """\
An athlete wants something changed inside their planned sessions. Each entry \
in `sessions` has `choices`: its parts, with what is there `now` and the \
`options` that could take its place. You pick replacements; you do not write \
workouts.

For every session return its `n` and `picks`: the `id` of each option that \
should replace what is there now, copied exactly. One option for each part \
that changes: the best one, not a list.

- Pick only for the parts `message` is about. Leave every other part out, so \
that it stays as it is. `conversation`, if present, is what was said before it.
- Pick what they name. If it is not among the options, pick the one closest to \
it in what it trains.
- If equipment is missing, replace every part whose option says it needs that \
equipment with one that does not.
- If they dislike or cannot do something, replace it with another option that \
trains the same thing.
- If nothing on offer does what they ask, return no picks for that session."""


def choose_schema(brief: dict) -> dict:
    """The reply's shape, with picks limited to the ids on offer."""
    ids: dict[str, None] = {}
    for s in brief.get("sessions") or []:
        for c in s.get("choices") or []:
            for o in c.get("options") or []:
                ids[str(o.get("id"))] = None
    schema = copy.deepcopy(CHOOSE_SCHEMA)
    if ids:
        item = schema["properties"]["sessions"]["items"]["properties"]["picks"]
        item["items"] = {"type": "string", "enum": list(ids)}
    return schema


WRITE_SYSTEM = """\
You are a coach writing up one week of training for one athlete. The week is \
already laid out: every session's day, sport, length, intensity and sets are \
decided. You name each session and coach the athlete through it.

For every entry in `sessions`, in order, return its `n` and:

- `title`: short and specific, under 60 characters. "Hill repeats on the \
trail", not "Run session". Keep the word "Brick" when one of the parts is a \
run off the bike.
- `parts`: one cue for each of the session's `parts`, in the same order. \
Each part's work is already decided in its `set`, and the athlete sees it \
just above your cue. Say how to do it well: technique, how it should feel, \
how to use the place it happens, fuelling on a long one. One short sentence, \
or "" when there is nothing useful to add. One cue per part, even when a \
part holds several exercises: three `parts` means exactly three cues.
- `why`: one sentence on what this session does for this athlete's goal.

Writing the cues:

- Never write a number that is not in that session: no new sets, times, \
paces, weights or distances. Do not repeat the `set` either.
- An `easy` session is easy from start to finish. Do not suggest pushing, \
surges or sprints in one.
- Use `where`, and any hill, loop or course named in `performance` or the \
athlete's notes, when it suits the session.
- Vary the sessions: two easy runs in a week should not read the same.
- `athlete_notes`, `athlete_request` and `block_intent` are the athlete's own \
words. Respect them in the content; `block_intent` is what this block is for, \
so say how a session serves it when it does. If they mention pain or injury, keep the work gentle \
around it and say to stop if it hurts.
- `past_event_reviews`, if present, are finished events and how they went, in \
the athlete's words. Where a session works on something they describe, say so \
in its cue or `why`. Never write as if one is still ahead.
- `reference_workouts`, if present, show the style wanted.

Write in the athlete's `units`. Also return `summary`: two sentences to the \
athlete on what the week is for."""

WRITE_SCHEMA = {
    "type": "object",
    "properties": {
        "sessions": {
            "type": "array",
            "items": {
                "type": "object",
                "properties": {
                    "n": {"type": "integer"},
                    "title": {"type": "string"},
                    "parts": {"type": "array", "items": {"type": "string"}},
                    "why": {"type": "string"},
                },
                "required": ["n", "title", "parts", "why"],
                "additionalProperties": False,
            },
        },
        "summary": {"type": "string"},
    },
    "required": ["sessions", "summary"],
    "additionalProperties": False,
}

ADJUST_SYSTEM = """\
You read an athlete's message about their training week and turn it into \
changes. You do not write workouts or rearrange the week: you only say what \
was asked for, and leave everything else empty.

`days` lists the week's dates with their weekdays; `sessions` is the week as \
planned, numbered by `n`. `conversation`, if present, is what was said before \
`message`, oldest first. Use it to understand `message`: an answer to your \
question, or "those changes", means what was asked for there, so return those \
changes in full. Changes it shows as done are already in `sessions`; do not \
repeat them, nor any the athlete turned down.

- `free_days`: dates the athlete cannot or does not want to train at all. \
"I'm away Tuesday and Wednesday" is both dates.
- `day_limits`: dates with less time than usual, and the minutes available.
- `avoid_sports`: sports to leave out this whole week, because of an injury or \
because they asked. A sore Achilles, calf, shin, knee or foot means no `run`, \
`ruck` or `hike`; a sore shoulder means no `swim`. Only what the message \
supports.
- `sport_changes`: wants `less` or `more` of a sport, without dropping it.
- `volume`: the whole week's amount. `same` unless they ask for a lighter or \
bigger week, or say they are tired, ill, or short of time all week. \
`much_less` for illness or exhaustion.
- `no_hard`: true when hard sessions should go: illness, exhaustion, pain, or \
they ask for an easy week.
- `moves`: a named session to another date. Use the session's `n`.
- `remove`: the `n` of sessions to drop. Only when they ask to drop a \
particular session.
- `add`: sessions to put in, one entry each: an extra workout, or a test. Give \
the `date` and `sport`. `test` is `none` for ordinary training; for a test, \
benchmark or time trial it is `ftp_20` (bike FTP), `css` (swim threshold), \
`run_threshold_30` (30-minute run), `cooper_12` (12-minute run), \
`run_time_trial` (a run over a set distance, with `miles`: 1 for a mile, 3.1 for \
a 5k), `one_rm` (a lift's max) or `ruck_time_trial`. `miles` and `minutes` are 0 \
unless they say. `hard` is true for intervals or other hard work. `indoors` is \
true when they want it inside. `instead_of` is 0: what they ask for is an \
addition, even on a day that already has that sport, and the app fits the other \
sessions round it. Only when they say to swap or replace a planned session, or to \
do this instead of it, is `instead_of` that session's `n`. The app writes any \
session you add, so you can always make a new one: "recreate today's swim", "redo \
it" or "if I delete it, can you make a new one?" is an `add` of the same sport on \
the same date with `instead_of` its `n`, and nothing in `remove`. If they give a rough time, \
such as early in the week, choose a day that fits; they see it before it is made.
- `keep_rest`: true only when they want the other sessions left as they are.
- `change_workouts`: the `n` of sessions where what is done should change, with \
the day and length left alone: another exercise, another kind of interval or \
ride, a workout from the library, a session written out another way (a swim \
as sets and repeats), or no access to some equipment. "Swap the \
squats for lunges" is every session whose `exercises` include squats; "no \
barbell this week" is every strength session that uses one. Never for a test: \
that is `add`.
- `question`: when the message cannot be acted on without an answer, even \
with `conversation`, or when it could mean different changes and you cannot \
tell which. Ask rather than guess: "Thursday is tricky" could mean less time \
that day or none at all. The question offers each reading as a choice, \
plainly and without leaning toward one: when it is about how much of \
something, one choice is more and one is less. The lists stay empty for what \
it asks about. A message \
that says what it wants needs no question. Otherwise "".
- `reply`: when the message asks something rather than for a change, the \
answer in one or two plain sentences, from what you know of training and the \
week shown. If they name an exercise or a session that the week does not \
have, change nothing for it and say here that it is not in the week. Never say \
here that you will change or have changed something: only the lists change the \
week. Never say you cannot create, add or write a session. Otherwise "".

`volume` follows what they want, not why: extra time, or feeling strong, is \
`more`; being busy, tired or ill is less.

A message that asks for no change to the week, such as a thank-you or a \
question, leaves every list empty, `volume` at `same` and `no_hard` false."""

_SPORT = {"type": "string", "enum": ["run", "bike", "swim", "strength", "ruck", "hike"]}


# What can be added by name. The same list is in api-go/internal/additions.go.
TESTS = ["ftp_20", "css", "run_threshold_30", "cooper_12", "run_time_trial", "one_rm",
         "ruck_time_trial"]


def adjust_schema(brief: dict) -> dict:
    """The reply's shape, with dates limited to the week's own.

    Left to itself a small model answers "Tuesday", or the date and the day
    together, and the change is lost.
    """
    dates = [str(d)[:10] for d in brief.get("days") or []]
    schema = copy.deepcopy(ADJUST_SCHEMA)
    if dates:
        date = {"type": "string", "enum": dates}
        props = schema["properties"]
        props["free_days"]["items"] = date
        props["day_limits"]["items"]["properties"]["date"] = date
        props["moves"]["items"]["properties"]["to"] = date
        props["add"]["items"]["properties"]["date"] = date
    return schema


ADJUST_SCHEMA = {
    "type": "object",
    "properties": {
        "free_days": {"type": "array", "items": {"type": "string"}},
        "day_limits": {"type": "array", "items": {
            "type": "object",
            "properties": {"date": {"type": "string"}, "minutes": {"type": "integer"}},
            "required": ["date", "minutes"], "additionalProperties": False}},
        "avoid_sports": {"type": "array", "items": _SPORT},
        "sport_changes": {"type": "array", "items": {
            "type": "object",
            "properties": {"sport": _SPORT, "change": {"type": "string", "enum": ["less", "more"]}},
            "required": ["sport", "change"], "additionalProperties": False}},
        "volume": {"type": "string", "enum": ["much_less", "less", "same", "more"]},
        "no_hard": {"type": "boolean"},
        "moves": {"type": "array", "items": {
            "type": "object",
            "properties": {"session": {"type": "integer"}, "to": {"type": "string"}},
            "required": ["session", "to"], "additionalProperties": False}},
        "remove": {"type": "array", "items": {"type": "integer"}},
        "add": {"type": "array", "items": {
            "type": "object",
            "properties": {
                "date": {"type": "string"}, "sport": _SPORT,
                "test": {"type": "string", "enum": ["none", *TESTS]},
                "miles": {"type": "number"}, "minutes": {"type": "integer"},
                "hard": {"type": "boolean"}, "indoors": {"type": "boolean"},
                "instead_of": {"type": "integer"}},
            "required": ["date", "sport", "test", "miles", "minutes", "hard", "indoors",
                         "instead_of"],
            "additionalProperties": False}},
        "keep_rest": {"type": "boolean"},
        "change_workouts": {"type": "array", "items": {"type": "integer"}},
        "question": {"type": "string"},
        "reply": {"type": "string"},
    },
    "required": ["free_days", "day_limits", "avoid_sports", "sport_changes", "volume",
                 "no_hard", "moves", "remove", "add", "keep_rest", "change_workouts",
                 "question", "reply"],
    "additionalProperties": False,
}


# Reading a message with tools (PLANNER_ADJUST=tools): the same changes as
# ADJUST_SCHEMA, made one at a time, with the week that results read back after
# each. Go carries them out: api-go/internal/adjust_tools.go has the same names.
ADJUST_TOOLS_SYSTEM = """\
You read an athlete's message about their training week and make the changes \
they ask for, with tools. The tools work on a draft: the athlete sees the \
changes and agrees before anything is final. You do not write workouts; the \
app does, and it moves other sessions where a change needs it.

`days` lists the week's dates with their weekdays; `sessions` is the week as \
planned, numbered by `n`. The numbers keep their meaning while you make \
changes. `conversation`, if present, is what was said before `message`, oldest \
first: an answer to your question, or "those changes", means what was asked for \
there, so make those changes in full. Changes it shows as done are already in \
`sessions`; do not repeat them, nor any the athlete turned down.

- Do what was asked and nothing else. Every tool answers with the week as it \
would be: check it against the message, and use `start_over` if you got it \
wrong. The app may have moved other sessions to fit; leave that to it.
- A sore Achilles, calf, shin, knee or foot means leaving out `run`, `ruck` \
and `hike` where the week has them; a sore shoulder means leaving out `swim`. \
Act on a complaint like that, without asking first.
- Illness or exhaustion: `make_easy`, and `change_volume` to `much_less`. \
Tired, or legs that hurt all over: `make_easy`. Short of time all week: \
`change_volume`. Extra time, or feeling strong: `change_volume` to `more`.
- Away, or cannot train, on a day: `keep_free`, once for each day. Less time on \
a day: `limit_day`.
- Another exercise, another kind of session, or equipment they do not have: \
`change_workout` for every session it touches. Dropping one session: \
`remove_session`. If they name something the week does not have, change \
nothing and say so.
- An extra session or a test is `add_session`. It is an addition even on a day \
that has that sport; give `instead_of` only when they say to swap.
- `ask` when the message could mean different changes and you cannot tell \
which: offer each reading as a choice, plainly. A message that says what it \
wants needs no question.
- A thank-you, or a question about training, needs no tool: answer it in one or \
two plain sentences.

When the draft is right, stop calling tools and reply with one short sentence."""


def _tool(name: str, about: str, **props: dict[str, Any]) -> dict[str, Any]:
    """A tool; a property marked optional may be left out."""
    required = [k for k, v in props.items() if not v.get("optional")]
    clean = {k: {x: y for x, y in v.items() if x != "optional"} for k, v in props.items()}
    return {"type": "function", "function": {
        "name": name, "description": about,
        "parameters": {"type": "object", "properties": clean, "required": required}}}


def adjust_tools(brief: dict) -> list[dict[str, Any]]:
    """The tools, with dates limited to the week's own."""
    dates = [str(d)[:10] for d in brief.get("days") or []]
    date: dict[str, Any] = {"type": "string"} | ({"enum": dates} if dates else {})
    n = {"type": "integer", "description": "a session's `n`"}
    return [
        _tool("keep_free", "No training on a date.", date=date),
        _tool("limit_day", "At most this many minutes on a date.", date=date,
              minutes={"type": "integer"}),
        _tool("move_session", "Move a session to another date.", session=n, date=date),
        _tool("remove_session", "Drop one session.", session=n),
        _tool("leave_out_sport", "None of a sport this week.", sport=_SPORT),
        _tool("change_sport", "Less or more of a sport, without dropping it.", sport=_SPORT,
              change={"type": "string", "enum": ["less", "more"]}),
        _tool("change_volume", "The whole week's amount of training.",
              volume={"type": "string", "enum": ["much_less", "less", "more"]}),
        _tool("make_easy", "Make every session easy: nothing hard this week."),
        _tool("add_session", "Put an extra session or a test in the week.", date=date, sport=_SPORT,
              test={"type": "string", "enum": ["none", *TESTS], "optional": True,
                    "description": "ftp_20: bike FTP; css: swim threshold; run_threshold_30: "
                                   "30-minute run; cooper_12: 12-minute run; run_time_trial: a "
                                   "run over `miles`; one_rm: a lift's max; ruck_time_trial"},
              miles={"type": "number", "optional": True,
                     "description": "a run time trial's distance: 1 for a mile, 3.1 for a 5k"},
              minutes={"type": "integer", "optional": True, "description": "only if they say"},
              hard={"type": "boolean", "optional": True, "description": "intervals or other hard work"},
              indoors={"type": "boolean", "optional": True},
              instead_of={"type": "integer", "optional": True,
                          "description": "the `n` of the session to swap for it, only if they ask"}),
        _tool("change_workout", "Change what is done in a session, keeping its day and length. "
                                "The app picks the replacement from their message.", session=n),
        _tool("leave_rest_alone", "They want every other session left as it is."),
        _tool("start_over", "Take back every change so far."),
        _tool("ask", "Ask the athlete a question, and stop here until they answer.",
              question={"type": "string"}),
    ]
