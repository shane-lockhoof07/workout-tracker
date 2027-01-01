"""The prompt that reads what was different about a meal (/meal).

Kept short, so that a local model answers quickly: it only names lines and foods. What a food is,
what it weighs and what the meal comes to is worked out in Go.
"""

import copy
from typing import Any

SYSTEM = """\
Somebody ate a meal that was not quite as its recipe says. Turn `message` into \
changes to `lines`, the ingredients as they are counted now. You do not \
calculate anything and never estimate calories or weights.

Each change has an `action`:
- `remove`: they did not have it. `line` is its `n`.
- `swap`: something else in its place ("X instead of Y", "used X for Y"). `line` \
is the `n` of what it replaces, `food` what they had.
- `amount`: more or less of a line that stays. `line` is its `n`.
- `add`: something that is not in `lines`. `line` is 0, `food` what it was.

`food` is the everyday name in a few words, with the brand if they said one, \
without an amount: "mission tortillas", "white kidney beans". It is "" for \
`remove` and `amount`.

`quantity` and `unit` are only what they said: "2 tortillas" is 2 and `piece`; \
"half a cup" is 0.5 and `cup`; "half the rice" is 0.5 and `times`; "twice as much \
cheese" or "double cheese" is 2 and `times`. When they gave no amount, `quantity` \
is 0 and `unit` is `piece`. Never make one up. `times` is only for more or less of \
what is there: "2 tablespoons" is 2 and `tbsp`.

`portion` is 1, unless they speak of the whole meal: "I only ate half of it" is \
0.5, "I had seconds, the same again" is 2. It covers every line, so do not list \
lines for it as well.

Rules:
- One change for each thing they said, and nothing they did not say. Every other \
line stays, so do not list it.
- Another kind of dish alone changes nothing: for "a burrito instead of a bowl, \
with 2 tortillas" only the tortillas are added. Do not add the dish as a food.
- If `lines` does not have what they left out, there is nothing to remove.
- `conversation`, if present, was said before, and is already done. An answer to \
its last question ("about 30 grams") is about the food in that question: if that \
food is in `lines`, it is an `amount` for that line.
- `question` is "" unless you cannot tell what they mean. Then ask in one short \
sentence, and leave out only the change you are unsure of.

Example. `lines`: 1 white rice, 2 chicken thighs, 3 black olives, 4 feta. \
`message`: "had it in a pita, no olives, tofu instead of chicken and double the \
feta". Changes: add "pita" quantity 0 unit piece; remove line 3; swap line 2 with \
food "tofu" quantity 0 unit piece; amount line 4 quantity 2 unit times. `portion` \
1, `question` ""."""

UNITS = ["piece", "times", "g", "oz", "lb", "ml", "cup", "tbsp", "tsp", "slice", "can", "serving"]

SCHEMA: dict[str, Any] = {
    "type": "object",
    "properties": {
        "changes": {
            "type": "array",
            "items": {
                "type": "object",
                "properties": {
                    "action": {"type": "string", "enum": ["remove", "swap", "amount", "add"]},
                    "line": {"type": "integer"},
                    "food": {"type": "string"},
                    "quantity": {"type": "number"},
                    "unit": {"type": "string", "enum": UNITS},
                },
                "required": ["action", "line", "food", "quantity", "unit"],
                "additionalProperties": False,
            },
        },
        "portion": {"type": "number"},
        "question": {"type": "string"},
    },
    "required": ["changes", "portion", "question"],
    "additionalProperties": False,
}


def schema(brief: dict[str, Any]) -> dict[str, Any]:
    """SCHEMA with only this meal's lines to choose from, and 0 for `add`."""
    s = copy.deepcopy(SCHEMA)
    lines = [x["n"] for x in brief.get("lines") or [] if isinstance(x, dict) and isinstance(x.get("n"), int)]
    s["properties"]["changes"]["items"]["properties"]["line"]["enum"] = [0, *lines]
    return s
