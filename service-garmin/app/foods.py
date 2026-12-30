"""Packaged foods by barcode, from Open Food Facts (https://openfoodfacts.org,
data under the Open Database License).

It lives here because this is the service that may reach the internet. Only the
barcode is sent. Open Food Facts also estimates vitamins and minerals from a
product's ingredients; those are left out, because a guess would look like a
figure from the label.
"""

import math
from typing import Any

import requests
from fastapi import APIRouter, HTTPException

router = APIRouter(prefix="/foods")

URL = "https://world.openfoodfacts.org/api/v2/product/{}.json"
FIELDS = "product_name,brands,serving_size,serving_quantity,nutriments"
# They ask every app to name itself. This names the program, not who runs it.
HEADERS = {"User-Agent": "workout-tracker-food-diary/1.0 (self-hosted)"}

G, MG, UG = 1, 1_000, 1_000_000
# Open Food Facts gives grams for everything but energy. Ours: what and unit.
NUTRIENTS = {
    "proteins": ("protein", G), "carbohydrates": ("carbs", G), "fat": ("fat", G), "fiber": ("fiber", G),
    "sugars": ("sugar", G), "added-sugars": ("added_sugar", G), "saturated-fat": ("saturated", G),
    "monounsaturated-fat": ("monounsaturated", G), "polyunsaturated-fat": ("polyunsaturated", G),
    "trans-fat": ("trans", G), "cholesterol": ("cholesterol", MG), "sodium": ("sodium", MG),
    "potassium": ("potassium", MG), "calcium": ("calcium", MG), "iron": ("iron", MG),
    "magnesium": ("magnesium", MG), "zinc": ("zinc", MG), "phosphorus": ("phosphorus", MG),
    "copper": ("copper", MG), "manganese": ("manganese", MG), "selenium": ("selenium", UG),
    "iodine": ("iodine", UG), "vitamin-a": ("vitamin_a", UG), "vitamin-c": ("vitamin_c", MG),
    "vitamin-d": ("vitamin_d", UG), "vitamin-e": ("vitamin_e", MG), "vitamin-k": ("vitamin_k", UG),
    "vitamin-b1": ("thiamin", MG), "vitamin-b2": ("riboflavin", MG), "vitamin-pp": ("niacin", MG),
    "pantothenic-acid": ("pantothenic", MG), "vitamin-b6": ("b6", MG), "vitamin-b9": ("folate", UG),
    "vitamin-b12": ("b12", UG), "caffeine": ("caffeine", MG),
}


def number(v: Any) -> float | None:
    try:
        n = float(v)
    except (TypeError, ValueError):
        return None
    return n if math.isfinite(n) and n >= 0 else None


def label(product: dict[str, Any]) -> dict[str, Any]:
    """A product as its label has it, for one serving, or for 100 g without one."""
    grams = number(product.get("serving_quantity"))
    serving = str(product.get("serving_size") or "").strip()
    if not grams or grams > 5000:
        grams, serving = 100.0, "100 g"
    have = product.get("nutriments") or {}
    per_100g: dict[str, float] = {}
    kcal, kj = number(have.get("energy-kcal_100g")), number(have.get("energy-kj_100g"))
    if kcal is None and kj is not None:
        kcal = kj / 4.184
    if kcal is not None:
        per_100g["energy"] = kcal
    for theirs, (ours, times) in NUTRIENTS.items():
        v = number(have.get(f"{theirs}_100g"))
        if v is not None:
            per_100g[ours] = v * times
    return {
        "name": str(product.get("product_name") or "").strip()[:200],
        "brand": str(product.get("brands") or "").strip()[:200],
        "serving": serving[:100],
        "grams": grams,
        "facts": {k: round(v * grams / 100, 4) for k, v in per_100g.items()},
    }


@router.get("/barcode/{code}")
def barcode(code: str) -> dict[str, Any]:
    if not (code.isascii() and code.isdigit() and 8 <= len(code) <= 14):
        raise HTTPException(400, "not a barcode")
    try:
        r = requests.get(URL.format(code), params={"fields": FIELDS}, headers=HEADERS, timeout=15)
        if r.status_code == 404:
            return {"found": False}
        r.raise_for_status()
        answer = r.json()
    except (requests.RequestException, ValueError):
        raise HTTPException(502, "Open Food Facts is not answering") from None
    if answer.get("status") != 1 or not isinstance(answer.get("product"), dict):
        return {"found": False}
    return {"found": True, **label(answer["product"])}
