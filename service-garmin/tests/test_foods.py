"""Open Food Facts: units, servings, and what is left out."""

import sys
from pathlib import Path
from types import SimpleNamespace

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

import pytest

from app import foods

SPREAD = {"product_name": " Spread ", "brands": "Acme", "serving_size": "1 tbsp (15 g)", "serving_quantity": "15",
          "nutriments": {"energy-kcal_100g": 540, "fat_100g": 30, "sodium_100g": 0.04, "vitamin-d_100g": "junk"},
          "nutriments_estimated": {"iron_100g": 0.004}}


def test_figures_are_for_a_serving_and_in_the_apps_units():
    got = foods.label(SPREAD)
    assert (got["name"], got["serving"], got["grams"]) == ("Spread", "1 tbsp (15 g)", 15)
    assert got["facts"] == {"energy": 81, "fat": 4.5, "sodium": 6}


def test_without_a_serving_it_is_per_100_g_and_kilojoules_will_do():
    got = foods.label({"nutriments": {"energy-kj_100g": 418.4}})
    assert (got["serving"], got["grams"], got["facts"]) == ("100 g", 100, {"energy": 100})


def test_an_unknown_product_is_an_answer_and_a_dead_server_is_not(monkeypatch):
    monkeypatch.setattr(foods.requests, "get", lambda *a, **k: SimpleNamespace(status_code=404))
    assert foods.barcode("12345678") == {"found": False}

    def down(*_, **__):
        raise foods.requests.ConnectionError

    monkeypatch.setattr(foods.requests, "get", down)
    with pytest.raises(foods.HTTPException) as e:
        foods.barcode("12345678")
    assert e.value.status_code == 502


def test_only_a_number_is_put_in_the_address():
    with pytest.raises(foods.HTTPException):
        foods.barcode("../../x12345")
