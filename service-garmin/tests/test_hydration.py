"""Hydration read and write.

Garmin's hydration log is strictly additive: every write appends to the day's
total and there is no overwrite, so a duplicate inflates the day permanently
and only a compensating negative undoes it. The Go API owns de-duplication;
what matters here is that the total is read correctly, because that read is
what the reconciliation compares against. A total misread as zero would make
the caller think nothing had been pushed and send the whole day again.
"""

from unittest.mock import MagicMock

import pytest

from app.client import GarminClient


@pytest.fixture
def client() -> GarminClient:
    c = GarminClient(user_id=1)
    c.api = MagicMock()
    c.username = "test_user"
    return c


def test_reads_the_daily_total(client: GarminClient) -> None:
    client.api.get_hydration_data.return_value = {"valueInML": 1250.0}
    assert client.hydration_total_ml("2026-09-22") == 1250.0


@pytest.mark.parametrize("key", ["valueInML", "dailyIntakeInML", "sumValueInML"])
def test_accepts_every_key_the_payload_has_used(client: GarminClient, key: str) -> None:
    # The field has moved between API versions. Reading the wrong one as zero
    # would make the caller resend a day that is already recorded.
    client.api.get_hydration_data.return_value = {key: 800.0}
    assert client.hydration_total_ml("2026-09-22") == 800.0


def test_a_day_with_no_hydration_reads_as_zero(client: GarminClient) -> None:
    client.api.get_hydration_data.return_value = {}
    assert client.hydration_total_ml("2026-09-22") == 0.0


def test_a_null_response_reads_as_zero(client: GarminClient) -> None:
    client.api.get_hydration_data.return_value = None
    assert client.hydration_total_ml("2026-09-22") == 0.0


def test_a_non_numeric_total_does_not_crash(client: GarminClient) -> None:
    # Defensive: a string here would otherwise propagate into arithmetic on
    # the Go side and fail somewhere far from the cause.
    client.api.get_hydration_data.return_value = {"valueInML": "lots"}
    assert client.hydration_total_ml("2026-09-22") == 0.0


def test_write_passes_the_timestamp_through(client: GarminClient) -> None:
    # The timestamp decides which day Garmin files the drink under, so it has
    # to survive the call unchanged.
    client.api.add_hydration_data.return_value = {"ok": True}
    client.add_hydration(250.0, "2026-09-22T08:30:00")

    client.api.add_hydration_data.assert_called_once_with(
        value_in_ml=250.0, timestamp="2026-09-22T08:30:00", cdate=None)


def test_a_negative_value_is_allowed(client: GarminClient) -> None:
    # The only way to undo an over-count, so it must not be filtered out.
    client.api.add_hydration_data.return_value = {"ok": True}
    client.add_hydration(-250.0, "2026-09-22T08:30:00")

    assert client.api.add_hydration_data.call_args.kwargs["value_in_ml"] == -250.0
