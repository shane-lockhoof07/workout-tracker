"""Import from Garmin Connect's own data export.

This is the fallback that makes the app survive the API breaking. Garmin
Connect exports a full archive on request, and `.fit` files come off the watch
directly — neither route depends on authentication working.

It also handles the case the API cannot: data from before an account existed,
or from a device that was never synced.
"""

from __future__ import annotations

import csv
import io
import logging
import zipfile
from datetime import datetime, timedelta
from typing import Any

import fitdecode

log = logging.getLogger(__name__)

# `.fit` sport enums, mapped onto the five the load model understands.
FIT_SPORT_MAP = {
    "running": "run", "trail_running": "run", "treadmill_running": "run",
    "cycling": "bike", "road_biking": "bike", "mountain_biking": "bike",
    "indoor_cycling": "bike", "virtual_activity": "bike",
    "swimming": "swim", "lap_swimming": "swim", "open_water_swimming": "swim",
    "training": "strength", "strength_training": "strength", "fitness_equipment": "strength",
    "hiking": "hike", "mountaineering": "hike", "rucking": "ruck",
    "walking": "walk", "indoor_walking": "walk", "casual_walking": "walk", "speed_walking": "walk",
    "hunting": "hunt",
}


def parse_fit(data: bytes) -> list[dict[str, Any]]:
    """Pull the session summaries out of a .fit file.

    Only the `session` messages are read — they carry the totals. The per-record
    stream is far larger and nothing in the load model needs it. A triathlon has
    a session for each leg, and one for each transition, which is left out.
    """
    out: list[dict[str, Any]] = []
    try:
        with fitdecode.FitReader(io.BytesIO(data)) as fit:
            for frame in fit:
                if not isinstance(frame, fitdecode.FitDataMessage):
                    continue
                if frame.name != "session":
                    continue

                def val(field: str) -> Any:
                    try:
                        return frame.get_value(field)
                    except KeyError:
                        return None

                start = val("start_time")
                sport = (val("sport") or "").lower()
                sub = (val("sub_sport") or "").lower()
                duration = val("total_timer_time") or val("total_elapsed_time") or 0
                if "transition" in (sport, sub):
                    continue

                out.append({
                    "start_time": start.isoformat() if isinstance(start, datetime) else None,
                    "sport": FIT_SPORT_MAP.get(sub) or FIT_SPORT_MAP.get(sport, "other"),
                    "sub_sport": sub or sport,
                    "duration_s": int(duration),
                    "distance_m": float(val("total_distance") or 0),
                    "elevation_gain_m": float(val("total_ascent") or 0),
                    "avg_hr": val("avg_heart_rate"),
                    "max_hr": val("max_heart_rate"),
                    "avg_power": val("avg_power"),
                    "calories": val("total_calories"),
                    "name": (val("event") or sport or "Activity").replace("_", " ").title(),
                    "source": "fit",
                })
    except Exception as e:  # noqa: BLE001
        log.warning("could not parse .fit: %s", e)
    return out


# Garmin's CSV export uses display headers, and they vary by locale and by
# which view produced the file. Match on a normalised form.
CSV_ALIASES = {
    "activity type": "sport", "date": "start_time", "title": "name",
    "distance": "distance_m", "time": "duration_s", "calories": "calories",
    "avg hr": "avg_hr", "max hr": "max_hr", "avg power": "avg_power",
    "total ascent": "elevation_gain_m", "elev gain": "elevation_gain_m",
}

CSV_SPORT_MAP = {
    "running": "run", "trail running": "run", "treadmill running": "run",
    "cycling": "bike", "road cycling": "bike", "mountain biking": "bike",
    "indoor cycling": "bike", "pool swim": "swim", "open water swimming": "swim",
    "strength training": "strength", "hiking": "hike", "walking": "walk",
    "rucking": "ruck",
}


def _dur_to_seconds(v: str) -> int:
    """Garmin writes durations as h:mm:ss, mm:ss, or a bare number."""
    v = (v or "").strip()
    if not v or v in ("--", "-"):
        return 0
    parts = v.split(":")
    try:
        nums = [float(p) for p in parts]
    except ValueError:
        return 0
    if len(nums) == 3:
        return int(nums[0] * 3600 + nums[1] * 60 + nums[2])
    if len(nums) == 2:
        return int(nums[0] * 60 + nums[1])
    return int(nums[0])


def _num(v: str) -> float:
    v = (v or "").replace(",", "").strip()
    if not v or v in ("--", "-"):
        return 0.0
    try:
        return float(v)
    except ValueError:
        return 0.0


def parse_csv(data: bytes) -> list[dict[str, Any]]:
    """Parse a Garmin Connect activities CSV export.

    Distances come out in the account's display units, which the export does
    not state. Values are assumed to be miles for distance and feet for
    elevation, since both accounts are set to imperial — and the result is
    flagged so the caller can say so.
    """
    text = data.decode("utf-8-sig", errors="replace")
    rows = list(csv.DictReader(io.StringIO(text)))
    out: list[dict[str, Any]] = []

    for r in rows:
        norm = {(k or "").strip().lower(): (v or "") for k, v in r.items()}
        mapped: dict[str, Any] = {"source": "csv"}
        for header, value in norm.items():
            key = CSV_ALIASES.get(header)
            if key:
                mapped[key] = value

        if not mapped.get("start_time"):
            continue

        sport_raw = (mapped.get("sport") or "").strip().lower()
        mapped["sport"] = CSV_SPORT_MAP.get(sport_raw, "other")
        mapped["sub_sport"] = sport_raw
        mapped["duration_s"] = _dur_to_seconds(str(mapped.get("duration_s", "")))
        # Imperial display units -> metres, matching how the app stores things.
        mapped["distance_m"] = _num(str(mapped.get("distance_m", ""))) * 1609.344
        mapped["elevation_gain_m"] = _num(str(mapped.get("elevation_gain_m", ""))) * 0.3048
        for k in ("avg_hr", "max_hr", "avg_power", "calories"):
            n = _num(str(mapped.get(k, "")))
            mapped[k] = int(n) if n else None

        ts = str(mapped["start_time"]).strip()
        for fmt in ("%Y-%m-%d %H:%M:%S", "%Y-%m-%d %H:%M", "%m/%d/%Y %H:%M", "%Y-%m-%d"):
            try:
                mapped["start_time"] = datetime.strptime(ts, fmt).isoformat()
                break
            except ValueError:
                continue
        else:
            continue  # unparseable date — skip rather than guess

        if mapped["duration_s"] > 0:
            out.append(mapped)

    return out


# Limits on what an export may expand to. A Garmin export holds many small
# files; anything far beyond these is a mistake or a zip bomb, and the
# service runs with a small memory limit.
MAX_MEMBER_BYTES = 32 << 20      # one .fit or .csv, uncompressed
MAX_TOTAL_BYTES = 1 << 30        # everything read from one archive
MAX_MEMBERS = 50_000


class ArchiveTooLarge(ValueError):
    pass


def _read_capped(z: zipfile.ZipFile, info: zipfile.ZipInfo, cap: int) -> bytes:
    """Read one member, never more than cap bytes, whatever its header says."""
    with z.open(info) as f:
        data = f.read(cap + 1)
    if len(data) > cap:
        raise ArchiveTooLarge(f"{info.filename} is larger than {cap >> 20} MB uncompressed")
    return data


def parse_archive(data: bytes) -> dict[str, Any]:
    """Parse a Garmin export .zip, which may hold .fit files, CSVs, or both."""
    activities: list[dict[str, Any]] = []
    fit_count = csv_count = failed = skipped = 0
    total = 0

    with zipfile.ZipFile(io.BytesIO(data)) as z:
        infos = z.infolist()
        if len(infos) > MAX_MEMBERS:
            raise ArchiveTooLarge(f"the archive has more than {MAX_MEMBERS} entries")
        for info in infos:
            lower = info.filename.lower()
            if info.is_dir() or "__macosx" in lower:
                continue
            if not lower.endswith((".fit", ".fit.gz", ".csv")):
                continue  # never decompressed
            if info.file_size > MAX_MEMBER_BYTES:
                skipped += 1
                continue
            try:
                raw = _read_capped(z, info, MAX_MEMBER_BYTES)
            except ArchiveTooLarge:
                skipped += 1
                continue
            except Exception:  # noqa: BLE001
                failed += 1
                continue
            total += len(raw)
            if total > MAX_TOTAL_BYTES:
                raise ArchiveTooLarge("the archive expands to more than 1 GB of activity files")

            if lower.endswith((".fit", ".fit.gz")):
                parsed = parse_fit(raw)
                if parsed:
                    activities.extend(parsed)
                    fit_count += 1
                else:
                    failed += 1
            else:
                rows = parse_csv(raw)
                activities.extend(rows)
                csv_count += len(rows)

    return {
        "activities": activities,
        "fit_files": fit_count,
        "csv_rows": csv_count,
        "failed": failed,
        "skipped_too_large": skipped,
    }


# Age-predicted max HR is a poor individual estimate, but it is a far better
# denominator than the max observed *within a single session* — on an easy run
# session-max is barely above session-average, which made every easy run score
# as hard.
DEFAULT_MAX_HR = 185


def infer_intensity(a: dict[str, Any], athlete_max_hr: int | None = None) -> str:
    """Garmin has no notion of intended intensity, so infer it from HR.

    Same heuristic as the API path, so imported and synced activities score
    consistently. It is a guess either way, and the session editor corrects it.
    """
    avg = a.get("avg_hr")
    mx = athlete_max_hr or DEFAULT_MAX_HR

    if avg and mx > 0:
        frac = avg / mx
        # Standard training zones as a fraction of max HR.
        if frac < 0.70:
            return "easy"
        if frac < 0.80:
            return "moderate"
        if frac < 0.88:
            return "hard"
        return "max"

    # No HR at all: duration is the only signal, and a long session is
    # overwhelmingly likely to have been an easy one.
    return "easy" if (a.get("duration_s") or 0) > 5400 else "moderate"
