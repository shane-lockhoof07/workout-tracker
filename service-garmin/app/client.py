"""Garmin Connect client.

Wraps `garminconnect` with the two things a nightly job actually needs: pacing
that respects Garmin's rate limits, and normalisation into the shape the Go API
expects. Everything here is deliberately defensive — this is an unofficial API
and fields come and go.
"""

from __future__ import annotations

import logging
import os
import time
from dataclasses import dataclass
from datetime import date, datetime, timedelta
from typing import Any, Iterator

from garminconnect import Garmin
from garminconnect.activity_details import parse_activity_detail_metrics

log = logging.getLogger(__name__)

# GARTH_HOME is kept as the variable name for continuity with the existing
# volume mount; the token format inside is the library's own.
TOKEN_ROOT = os.getenv("GARMIN_TOKEN_DIR") or os.getenv("GARTH_HOME", "/data/garth")


def token_dir_for(user_id: int) -> str:
    """Where one user's tokens live.

    Each account gets its own subdirectory. Sharing one directory would mean
    the second login silently overwrites the first, and every later sync would
    return that account's activities for both users — data attributed to the
    wrong person, with nothing in the logs to say so.
    """
    return os.path.join(TOKEN_ROOT, f"user-{int(user_id)}")

# Garmin rate-limits aggressively. This library exposes bulk date-range
# endpoints, so a backfill is far fewer requests than it used to be — but
# pacing still matters on the per-activity detail calls.
MIN_REQUEST_INTERVAL_S = float(os.getenv("GARMIN_REQ_INTERVAL", "1.0"))

# How far back to fetch stress and body-battery gap-fills, which cost one
# paced request per day. Everything else in daily_metrics comes from bulk
# range endpoints and is effectively free over any window.
STRESS_LOOKBACK_DAYS = int(os.getenv("GARMIN_STRESS_DAYS", "21"))

# How long the sets of a strength session from before the sync's window are kept
# before they are read again. An hour short of a day, so a daily job at a fixed
# time does not find them just young enough to skip.
SETS_KEPT_S = 23 * 3600

# Garmin's sport names are many and inconsistent. Map them onto the five the
# load model understands; anything unrecognised becomes "other" rather than
# being dropped, so it still counts toward fitness.
SPORT_MAP = {
    "running": "run", "trail_running": "run", "treadmill_running": "run",
    "track_running": "run", "indoor_running": "run", "virtual_run": "run",
    "cycling": "bike", "road_biking": "bike", "mountain_biking": "bike",
    "gravel_cycling": "bike", "indoor_cycling": "bike", "virtual_ride": "bike",
    "cyclocross": "bike", "e_bike_fitness": "bike",
    "lap_swimming": "swim", "open_water_swimming": "swim", "swimming": "swim",
    "strength_training": "strength", "indoor_cardio": "strength",
    "hiit": "strength", "pilates": "strength", "yoga": "strength",
    "hiking": "hike", "mountaineering": "hike", "backcountry_skiing": "hike",
    # A walk is not a hike. Most are the dog or the shops, and scored as hikes
    # they put more load on the legs than all the running did.
    "walking": "walk", "indoor_walking": "walk", "casual_walking": "walk",
    "speed_walking": "walk",
    "rucking": "ruck",
}

# Activities made of others, one after the next: a triathlon, a brick.
MULTISPORT_TYPES = {"multi_sport", "multisport", "triathlon", "duathlon"}


@dataclass
class SyncState:
    """Backfill progress, so an interrupted run resumes."""
    running: bool = False
    total: int = 0
    fetched: int = 0
    oldest_seen: str | None = None
    started_at: str | None = None
    finished_at: str | None = None
    error: str | None = None
    rate_limited: int = 0


class GarminClient:
    """One Garmin session. Instances are per user, never shared."""

    def __init__(self, user_id: int) -> None:
        self.user_id = int(user_id)
        self.token_dir = token_dir_for(user_id)
        self._last_request = 0.0
        self.state = SyncState()
        self.api: Garmin | None = None
        self.username: str | None = None
        # Races already split into legs: activity id -> legs. The sync reads the
        # same recent activities every hour, and a race does not change.
        self._legs: dict[int, list[dict[str, Any]]] = {}
        # Strength sets already read: activity id -> (when, sets). See add_sets.
        self._sets: dict[int, tuple[float, list[dict[str, Any]]]] = {}
        # The number Garmin files gear under, which never changes.
        self._profile_number: int | None = None
        # A login paused waiting for an MFA code: (api, client_state).
        self._pending: tuple[Garmin, Any] | None = None

    # --- auth -----------------------------------------------------------
    #
    # The library's login(tokenstore=path) does the whole job: it loads a
    # cached token if one exists, refreshes it when it is close to expiring,
    # falls back to credentials when it cannot, and persists the result. It
    # also detects a stale cache that the API rejects and re-logs in rather
    # than failing — so there is nothing to hand-roll here.

    def resume(self) -> bool:
        """Load persisted tokens. Returns False when a login is needed."""
        if self.api is not None:
            return True
        try:
            # return_on_mfa here too, not just on a fresh login.
            #
            # Without it the library falls back to a blocking console prompt
            # the moment a stored token needs re-verification — there is no
            # console, so it raises, and the handler below reports "no usable
            # token". An MFA account then appears to lose its connection on
            # every restart despite having a perfectly good token on disk.
            api = Garmin(return_on_mfa=True)
            result, state = api.login(tokenstore=self.token_dir)

            if result == "needs_mfa":
                # The stored token is no longer sufficient on its own. Hold the
                # partial login so a code can finish it, and report honestly
                # that a code is needed rather than that the token is bad.
                self._pending = (api, state)
                log.info("user %d: stored token needs an MFA code", self.user_id)
                return False

            # login() loads the profile, so a populated name means the token
            # was actually accepted rather than merely parsed.
            self.username = api.display_name or api.full_name
            if not self.username:
                raise RuntimeError("token loaded but no profile returned")
            self.api = api
            return True
        except Exception as e:  # noqa: BLE001 — any failure means "log in again"
            log.info("user %d: no usable token: %s", self.user_id, e)
            self.api = None
            return False

    def login(self, email: str, password: str) -> dict[str, Any]:
        """Begin a login. Returns {"mfa_required": True} when a code is needed.

        return_on_mfa makes the library hand back a client_state rather than
        blocking on a console prompt — the only workable shape for a web UI,
        where there is nobody at a terminal to type into.
        """
        # The library writes into this directory but does not create it.
        os.makedirs(self.token_dir, exist_ok=True)
        api = Garmin(email=email, password=password, verify_login=True,
                     return_on_mfa=True)
        result, state = api.login(tokenstore=self.token_dir)

        if result == "needs_mfa":
            # Hold the half-finished login until the code arrives. Kept in
            # memory only: it is worthless within minutes and writing it to
            # disk would persist a live authentication handle.
            self._pending = (api, state)
            log.info("user %d: MFA code required", self.user_id)
            return {"mfa_required": True}

        self._finish(api)
        return {"mfa_required": False, **self.token_status()}

    def submit_mfa(self, code: str) -> dict[str, Any]:
        """Complete a login that was waiting on an MFA code."""
        if not self._pending:
            raise RuntimeError(
                "no login is waiting for a code — start again with email and password")
        api, state = self._pending
        try:
            api.resume_login(state, code.strip())
        except Exception:
            # Clear on failure so a wrong code cannot be retried against a
            # state Garmin has already rejected — that fails confusingly
            # rather than saying the code was wrong.
            self._pending = None
            raise
        self._pending = None
        self._finish(api)
        return self.token_status()

    def _finish(self, api: Garmin) -> None:
        self.api = api
        self.username = api.display_name or api.full_name
        self._persist(api)
        log.info("user %d logged in as %s, tokens in %s",
                 self.user_id, self.username, self.token_dir)
        self._verify_persisted()

    def _persist(self, api: Garmin) -> None:
        """Write the token to disk ourselves.

        The library only persists when it completes a login internally: with
        return_on_mfa=True it returns the client_state *before* reaching its
        own dump(), and resume_login() — which finishes the MFA — takes no
        tokenstore and writes nothing at all.

        The result was an account with MFA authenticating perfectly and never
        saving anything. It worked until the pod restarted, then looked like
        the deploy had broken Garmin. An account without MFA was unaffected,
        which is why only one of the two users kept losing their connection.

        dump() creates the directory 0700 and writes the file 0600 atomically,
        so this matches exactly what the library's own path produces.
        """
        try:
            os.makedirs(self.token_dir, exist_ok=True)
            api.client.dump(self.token_dir)
        except Exception as e:  # noqa: BLE001 — never fail a good login over this
            log.error(
                "user %d: could not write token to %s (%s). The session works "
                "now but will not survive a restart.",
                self.user_id, self.token_dir, e)

    def _verify_persisted(self) -> None:
        """Check the token actually reached disk, and say so loudly if not.

        A login that succeeds in memory but fails to persist is the worst
        possible outcome: everything works, syncs run, the UI says connected —
        and then the next pod restart silently loses the connection, which
        looks like the deployment breaking Garmin rather than a write that
        never happened. That failure mode cost three separate debugging
        sessions before it was understood.

        The library writes the token itself and does not report whether it
        worked, so this checks afterwards rather than wrapping the call.
        """
        try:
            files = os.listdir(self.token_dir)
        except OSError as e:
            log.error(
                "user %d: TOKEN NOT PERSISTED — cannot read %s (%s). The login "
                "works now but will be lost on the next restart. Check that "
                "the volume is mounted and writable by uid %d.",
                self.user_id, self.token_dir, e, os.getuid())
            return

        if not files:
            log.error(
                "user %d: TOKEN NOT PERSISTED — %s is empty after a successful "
                "login. The session works now but will not survive a restart. "
                "Most likely the mount is read-only or owned by another uid "
                "(running as %d:%d).",
                self.user_id, self.token_dir, os.getuid(), os.getgid())
            return

        log.info("user %d: token persisted (%s)", self.user_id, ", ".join(sorted(files)))

    def token_persisted(self) -> bool:
        """Whether a token exists on disk for this user.

        Distinct from being authenticated: an in-memory session with nothing on
        disk is live now and gone after the next restart.
        """
        try:
            return bool(os.listdir(self.token_dir))
        except OSError:
            return False

    def token_status(self) -> dict[str, Any]:
        if not self.resume():
            # A stored token that only needs a code is a different situation
            # from having none: asking for the password again would be wrong,
            # and would look like the connection had been lost.
            if self._pending:
                return {
                    "authenticated": False,
                    "mfa_required": True,
                    "reason": "a verification code is needed to resume",
                }
            return {
                "authenticated": False,
                "reason": "no valid token — credentials needed",
            }
        expires = None
        try:
            tok = getattr(self.api.client, "oauth2_token", None)
            if tok is not None and getattr(tok, "expires_at", None):
                expires = datetime.fromtimestamp(tok.expires_at).isoformat()
        except Exception:  # noqa: BLE001 — expiry is informational only
            pass
        persisted = self.token_persisted()
        out = {
            "authenticated": True,
            "username": self.username,
            "full_name": getattr(self.api, "full_name", None),
            "expires_at": expires,
            "library": "garminconnect",
            # Authenticated and persisted are different claims. Without this
            # the UI cannot distinguish a connection that will survive a
            # redeploy from one that exists only in this process's memory.
            "token_persisted": persisted,
        }
        if not persisted:
            out["warning"] = (
                "Connected, but no token was written to disk — this connection "
                "will be lost when the service restarts. The token volume is "
                "probably not writable."
            )
        return out

    # --- pacing ---------------------------------------------------------
    def _pace(self) -> None:
        elapsed = time.time() - self._last_request
        if elapsed < MIN_REQUEST_INTERVAL_S:
            time.sleep(MIN_REQUEST_INTERVAL_S - elapsed)
        self._last_request = time.time()

    def _call(self, fn, *args, **kwargs) -> Any:
        """One paced library call, with backoff on rate limiting."""
        for attempt in range(5):
            self._pace()
            try:
                return fn(*args, **kwargs)
            except Exception as e:  # noqa: BLE001
                msg = str(e)
                if "429" in msg or "too many" in msg.lower() or "rate" in msg.lower():
                    self.state.rate_limited += 1
                    wait = 30 * (attempt + 1)
                    log.warning("rate limited, backing off %ds", wait)
                    time.sleep(wait)
                    continue
                raise
        raise RuntimeError("giving up after repeated rate limiting")

    # --- hydration ------------------------------------------------------
    #
    # Garmin's hydration log is strictly additive: each write appends
    # valueInML to that day's running total, and there is no "set today to X"
    # operation. A duplicate write therefore inflates the day permanently, and
    # the only remedy is a compensating negative. Everything here is shaped by
    # that — read before writing, and let the caller decide.

    def hydration(self, cdate: str) -> dict[str, Any]:
        """The day's hydration, as Garmin holds it. cdate is YYYY-MM-DD."""
        return self._call(self.api.get_hydration_data, cdate) or {}

    def hydration_total_ml(self, cdate: str) -> float:
        """Just the day's total in ml, or 0.0 when Garmin has nothing.

        The payload has carried the total under different keys across API
        versions, so try each rather than assume — a missing key read as zero
        would make the reconciliation think nothing had been pushed and send
        everything again.
        """
        data = self.hydration(cdate)
        for key in ("valueInML", "dailyIntakeInML", "sumValueInML"):
            v = data.get(key)
            if isinstance(v, (int, float)):
                return float(v)
        return 0.0

    def add_hydration(self, value_ml: float, timestamp: str | None = None,
                      cdate: str | None = None) -> dict[str, Any]:
        """Append to the hydration log. Positive adds, negative subtracts.

        timestamp is 'YYYY-MM-DDThh:mm:ss'; when given, Garmin files the entry
        under that timestamp's own date.
        """
        return self._call(self.api.add_hydration_data,
                          value_in_ml=value_ml,
                          timestamp=timestamp,
                          cdate=cdate) or {}

    # --- activities -----------------------------------------------------
    def activities(self, start: int = 0, limit: int = 50) -> list[dict[str, Any]]:
        raw = self._call(self.api.get_activities, start, limit)
        return [self._normalise_activity(a) for a in (raw or [])]

    def activities_by_date(self, start: str, end: str) -> list[dict[str, Any]]:
        """Bulk date-range fetch — far fewer requests than paging."""
        raw = self._call(self.api.get_activities_by_date, start, end)
        return [self._normalise_activity(a) for a in (raw or [])]

    def strength_sets(self, activity_id: int) -> list[dict[str, Any]] | None:
        """Garmin's per-set data. Often incomplete — exercise names are
        frequently missing or wrong, which is why the UI makes every set
        editable. None when they could not be read."""
        try:
            raw = self._call(self.api.get_activity_exercise_sets, activity_id)
        except Exception:  # noqa: BLE001
            return None

        out: list[dict[str, Any]] = []
        for i, s in enumerate((raw or {}).get("exerciseSets", []) or []):
            if s.get("setType") != "ACTIVE":
                continue  # rest sets carry no information
            exercises = s.get("exercises") or []
            name = ""
            if exercises:
                name = (exercises[0].get("name") or "").replace("_", " ").title()
            weight_g = s.get("weight")
            out.append({
                "exercise": name or "Unknown",
                "set_num": i + 1,
                "reps": s.get("repetitionCount") or 0,
                # Garmin reports grams; the app stores kilograms.
                "weight_kg": round((weight_g or 0) / 1000, 2),
                "duration_s": int(s.get("duration") or 0),
                "source": "garmin",
            })
        return out

    def add_sets(self, activity: dict[str, Any], days: int) -> dict[str, Any]:
        """Give a strength activity its sets.

        They cost a paced request each, and the hourly sync lists months of
        sessions. So only those of the last `days` are read every time, which
        is when they get corrected in Garmin Connect; an older session's are
        read again once a day.
        """
        aid = activity.get("garmin_activity_id")
        if activity["sport"] != "strength" or not aid:
            return activity
        recent = (activity.get("start_time") or "")[:10] >= (date.today() - timedelta(days=days)).isoformat()
        read_at, sets = self._sets.get(aid, (None, []))
        if recent or read_at is None or time.time() - read_at >= SETS_KEPT_S:
            fresh = self.strength_sets(aid)
            if fresh is not None:
                sets = fresh
                self._sets[aid] = (time.time(), fresh)
        if sets:
            activity["strength_sets"] = sets
        return activity

    def laps(self, activity_id: int) -> list[dict[str, Any]]:
        """What the watch recorded in each lap. In a pool a lap is a repeat,
        and the time at the wall one of its own with no distance."""
        raw = self._call(self.api.get_activity_splits, activity_id) or {}
        out: list[dict[str, Any]] = []
        for lap in raw.get("lapDTOs") or []:
            if not lap.get("duration"):
                continue
            out.append({
                "duration_s": round(float(lap["duration"]), 1),
                "distance_m": round(float(lap.get("distance") or 0), 1),
                "avg_hr": round(lap.get("averageHR") or 0),
                "avg_power": round(lap.get("averagePower") or 0),
                "kind": str(lap.get("intensityType") or "").lower(),
            })
        if not out:
            log.warning("activity %s has no laps: the answer has %s", activity_id, sorted(raw))
        return out

    def gear(self) -> list[dict[str, Any]]:
        """The bikes, shoes and other gear in the account, each with the ids of
        the activities it was used on: a request per piece, where asking each
        activity for its gear would be a request per activity. Retired gear is
        listed without them (None), as they no longer change."""
        if self._profile_number is None:
            try:
                device = self._call(self.api.get_device_last_used) or {}
            except Exception as e:  # noqa: BLE001 — an account without a device
                log.info("user %d: no last used device: %s", self.user_id, e)
                device = {}
            number = device.get("userProfileNumber") or (self._call(self.api.get_user_profile) or {}).get("id")
            if not number:
                raise RuntimeError("Garmin gave no profile number")
            self._profile_number = int(number)
        out = []
        for g in self._call(self.api.get_gear, self._profile_number) or []:
            if not (uuid := g.get("uuid")):
                continue
            retired = str(g.get("gearStatusName") or "").lower() == "retired"
            used = None
            if not retired:
                acts = self._call(self.api.get_gear_activities, uuid) or []
                used = [i for i in (self._activity_id(a) for a in acts) if i]
            out.append({
                "id": uuid,
                "name": g.get("displayName") or g.get("customMakeModel") or g.get("gearTypeName") or "Gear",
                "kind": g.get("gearTypeName") or "",
                "retired": retired,
                "activities": used,
            })
        return out

    def recording(self, activity_id: int) -> dict[str, list[float]]:
        """The activity from moment to moment: seconds on the timer, metres so
        far, heart rate and watts, 0 where the watch had none. Garmin thins it
        to 2000 points, so an hour has one about every 2 s."""
        raw = self._call(self.api.get_activity_details, activity_id) or {}
        out: dict[str, list[float]] = {"t": [], "d": [], "hr": [], "w": []}
        metres = 0.0
        for p in parse_activity_detail_metrics(raw):
            t = p.get("sumDuration")
            if t is None or (out["t"] and round(float(t), 1) <= out["t"][-1]):
                continue  # the timer was stopped
            # The distance has gaps where the signal was lost.
            metres = max(metres, float(p.get("sumDistance") or 0))
            out["t"].append(round(float(t), 1))
            out["d"].append(round(metres, 1))
            out["hr"].append(round(p.get("directHeartRate") or 0))
            out["w"].append(round(p.get("directPower") or 0))
        if not out["t"]:
            log.warning("activity %s has no recording: the answer has %s", activity_id, sorted(raw))
        return out

    def add_legs(self, activity: dict[str, Any]) -> dict[str, Any]:
        """Give a multisport activity its legs, each shaped like an activity.

        Garmin lists a triathlon as one activity of type multi_sport and names
        its parts only in the activity's own record. Without them a race is
        six hours of "other": no swim, no ride, no run. Transitions are left
        out, being neither training nor a sport; the gap between two legs'
        times still shows how long they took.

        A failure leaves the activity whole, and the next sync tries again.
        """
        aid = activity.get("garmin_activity_id")
        if activity.get("sub_sport") not in MULTISPORT_TYPES or not aid:
            return activity
        if aid not in self._legs:
            try:
                parent = self._call(self.api.get_activity, aid) or {}
                meta = parent.get("metadataDTO") or {}
                ids = meta.get("childIds") or []
                if not ids:
                    log.warning("multisport activity %s names no legs: metadata has %s",
                                aid, sorted(meta))
                    return activity
                children = [self._call(self.api.get_activity, i) or {} for i in ids]
            except Exception as e:  # noqa: BLE001
                log.warning("could not read the legs of activity %s: %s", aid, e)
                return activity
            self._legs[aid] = [leg for c in children if (leg := self._leg(c))]
        if self._legs[aid]:
            activity["legs"] = self._legs[aid]
        return activity

    @staticmethod
    def _leg(child: dict[str, Any]) -> dict[str, Any] | None:
        """One leg, or None for a transition or a leg with no start or length.

        A single activity's record keeps its totals under summaryDTO and
        spells some of them differently from the list.
        """
        s = child.get("summaryDTO") or {}
        kind = child.get("activityTypeDTO") or child.get("activityType") or {}
        if "transition" in (kind.get("typeKey") or "").lower():
            return None
        if not child.get("activityId") or not s.get("startTimeLocal") or not s.get("duration"):
            return None
        leg = GarminClient._normalise_activity({
            **s,
            "activityId": child["activityId"],
            "activityName": child.get("activityName"),
            "activityType": kind,
            "avgPower": s.get("averagePower"),
            "normPower": s.get("normalizedPower"),
        })
        # This endpoint writes tenths of a second, which the list does not.
        leg["start_time"] = str(leg["start_time"]).split(".")[0]
        return leg

    def backfill(self, years: int = 3) -> Iterator[dict[str, Any]]:
        """Walk backwards through history, yielding activities as they arrive.

        Uses the date-range endpoint in quarterly chunks: far fewer requests
        than paging, and each chunk is a natural checkpoint. Yields rather than
        accumulating so the caller persists incrementally — a three-year pull
        that fails partway should not lose what it already fetched.
        """
        self.state = SyncState(running=True, started_at=datetime.now().isoformat())
        today = date.today()
        cutoff = today - timedelta(days=365 * years)

        try:
            chunk_end = today
            while chunk_end > cutoff:
                chunk_start = max(cutoff, chunk_end - timedelta(days=90))
                batch = self.activities_by_date(
                    chunk_start.isoformat(), chunk_end.isoformat())
                for a in batch:
                    self.state.fetched += 1
                    self.state.oldest_seen = (a.get("start_time") or "")[:10]
                    yield self.add_legs(a)
                chunk_end = chunk_start - timedelta(days=1)
        except Exception as e:  # noqa: BLE001
            self.state.error = str(e)
            log.exception("backfill failed")
        finally:
            self.state.running = False
            self.state.finished_at = datetime.now().isoformat()

    # --- daily metrics --------------------------------------------------
    #
    # Field names below were verified against live responses rather than
    # guessed. Garmin nests almost everything under "values", and the names
    # are not the obvious ones — sleep is `totalSleepTimeInSeconds`, not
    # `sleepTimeSeconds`; resting HR is `value`, not `restingHeartRate`.

    # Body battery rejects ranges over 30 days outright ("requested date range
    # is too big"), so it is fetched in chunks.
    BODY_BATTERY_MAX_DAYS = 28

    def daily_metrics(self, days: int = 30) -> list[dict[str, Any]]:
        """Sleep, HRV, resting HR, stress and Body Battery for a date range.

        Each source is fetched independently: a gap or an outage in one metric
        must not discard the others.
        """
        end_d = date.today()
        start_d = end_d - timedelta(days=days)
        start_s, end_s = start_d.isoformat(), end_d.isoformat()

        rows: dict[str, dict[str, Any]] = {}

        def row(d: str) -> dict[str, Any]:
            return rows.setdefault(d, {"date": d})

        # Sleep — also the best source of resting HR and overnight HRV, since
        # it returns all three in one call.
        try:
            for s_ in self._call(self.api.get_sleep_daily, start_s, end_s) or []:
                d = s_.get("calendarDate")
                v = s_.get("values") or {}
                if not d or not v:
                    continue
                if secs := v.get("totalSleepTimeInSeconds"):
                    row(d)["sleep_h"] = round(secs / 3600, 1)
                if (score := v.get("sleepScore")) is not None:
                    row(d)["sleep_score"] = int(score)
                if rhr := v.get("restingHeartRate"):
                    row(d)["resting_hr"] = int(rhr)
                if hrv := v.get("avgOvernightHrv"):
                    row(d)["hrv_ms"] = int(hrv)
        except Exception as e:  # noqa: BLE001
            log.warning("sleep fetch failed: %s", e)

        # Resting HR from its own endpoint, for days with no sleep record.
        try:
            for h in self._call(self.api.get_rhr_daily, start_s, end_s) or []:
                d = h.get("calendarDate")
                v = h.get("value")
                if d and v and "resting_hr" not in row(d):
                    row(d)["resting_hr"] = int(v)
        except Exception as e:  # noqa: BLE001
            log.warning("resting HR fetch failed: %s", e)

        # HRV from its own endpoint, likewise as a fallback.
        try:
            hrv = self._call(self.api.get_hrv_data_range, start_s, end_s)
            for h in (hrv or {}).get("hrvSummaries", []) or []:
                d = h.get("calendarDate")
                v = h.get("lastNightAvg") or h.get("weeklyAvg")
                if d and v and "hrv_ms" not in row(d):
                    row(d)["hrv_ms"] = int(v)
        except Exception as e:  # noqa: BLE001
            log.warning("HRV fetch failed: %s", e)

        # Body weight, from a smart scale or a manual entry in Connect.
        #
        # Worth pulling for more than the number itself: bodyweight is the
        # denominator in the ruck load factor — 1 + 1.8·(pack/bodyweight) — and
        # in power-to-weight for the bike prediction. Until now the only way to
        # set it was logging a body-composition test by hand, so most athletes
        # ran on a stale or default figure.
        #
        # A bulk range call, so it costs one request per sync regardless of
        # window.
        try:
            comp = self._call(self.api.get_body_composition, start_s, end_s)
            for w in (comp or {}).get("dateWeightList", []) or []:
                d = w.get("calendarDate")
                # Garmin returns grams.
                grams = w.get("weight")
                if not d or not grams:
                    continue
                row(d)["weight_kg"] = round(grams / 1000, 2)
                if (fat := w.get("bodyFat")) is not None:
                    row(d)["body_fat_pct"] = round(float(fat), 1)
        except Exception as e:  # noqa: BLE001 — a missing scale is normal
            log.warning("body composition fetch failed: %s", e)

        # Body battery, chunked to stay under the range limit.
        chunk_start = start_d
        while chunk_start <= end_d:
            chunk_end = min(end_d, chunk_start + timedelta(days=self.BODY_BATTERY_MAX_DAYS))
            try:
                for b in self._call(self.api.get_body_battery,
                                    chunk_start.isoformat(), chunk_end.isoformat()) or []:
                    d = b.get("date")
                    if not d:
                        continue
                    levels = [x[1] for x in (b.get("bodyBatteryValuesArray") or [])
                              if isinstance(x, list) and len(x) > 1
                              and isinstance(x[1], (int, float))]
                    if levels:
                        row(d)["body_battery_high"] = int(max(levels))
            except Exception as e:  # noqa: BLE001
                log.warning("body battery %s..%s failed: %s",
                            chunk_start, chunk_end, e)
            chunk_start = chunk_end + timedelta(days=1)

        # Stress has no bulk endpoint, so it comes from the daily summary —
        # one request per day, paced at roughly one a second.
        #
        # Capped hard, and low. At 60 days this alone added a minute to every
        # sync before anything returned, for the least useful metric in the
        # set: nothing in the app reads stress beyond the recent recovery
        # picture. Sleep, HRV and resting HR all come from bulk range calls
        # and cover the full window regardless of this cap.
        stress_days = min(days, STRESS_LOOKBACK_DAYS)
        for i in range(stress_days):
            d = (end_d - timedelta(days=i)).isoformat()
            try:
                st = self._call(self.api.get_stats, d) or {}
                if (v := st.get("averageStressLevel")) is not None and v >= 0:
                    row(d)["stress_avg"] = int(v)
                # What the day burned. Today's is what it has come to so far.
                if total := st.get("totalKilocalories"):
                    row(d)["total_kcal"] = round(float(total))
                    row(d)["active_kcal"] = round(float(st.get("activeKilocalories") or 0))
                # These fill any remaining gaps from the bulk calls.
                if "body_battery_high" not in row(d):
                    if bb := st.get("bodyBatteryHighestValue"):
                        row(d)["body_battery_high"] = int(bb)
                if "resting_hr" not in row(d):
                    if rhr := st.get("restingHeartRate"):
                        row(d)["resting_hr"] = int(rhr)
            except Exception as e:  # noqa: BLE001
                log.debug("daily stats %s failed: %s", d, e)

        return [r for _, r in sorted(rows.items()) if len(r) > 1]

    # --- normalisation --------------------------------------------------
    @staticmethod
    def _activity_id(a: dict[str, Any]) -> int:
        """Garmin's id for an activity, whatever it chose to call it.

        Returns 0 when there genuinely is none, which the Go side handles by
        falling back to sport plus start time.
        """
        # The names actually seen, most specific first.
        for key in ("activityId", "activityid", "activity_id"):
            v = a.get(key)
            if isinstance(v, (int, float)) and v > 0:
                return int(v)
            if isinstance(v, str) and v.isdigit():
                return int(v)

        # Nested shapes.
        for outer in ("activity", "summarizedActivity"):
            inner = a.get(outer)
            if isinstance(inner, dict):
                v = inner.get("activityId") or inner.get("activityid")
                if isinstance(v, (int, float)) and v > 0:
                    return int(v)

        # Last resort: any key ending in "activityid" with a large integer
        # value. Garmin has renamed this field before and will again.
        for k, v in a.items():
            if not k.lower().endswith("activityid"):
                continue
            if isinstance(v, (int, float)) and v > 1000:
                return int(v)
            if isinstance(v, str) and v.isdigit() and len(v) > 3:
                return int(v)

        log.debug("activity has no recognisable id: keys=%s", sorted(a)[:15])
        return 0

    @staticmethod
    def _normalise_activity(a: dict[str, Any]) -> dict[str, Any]:
        """Map Garmin's shape onto the app's, keeping the raw payload.

        Raw JSON is retained so a later parsing change can be re-run against
        history without re-fetching — the expensive part is the network, not
        the parsing.
        """
        type_key = ((a.get("activityType") or {}).get("typeKey") or "").lower()
        sport = SPORT_MAP.get(type_key, "other")

        duration_s = int(a.get("duration") or 0)
        avg_hr = a.get("averageHR")
        max_hr = a.get("maxHR")

        # Garmin has no notion of intended intensity, so infer it from average
        # HR against an assumed max. Dividing by the session's own max would be
        # wrong: on an easy run those two are nearly equal, which would make
        # every easy session look hard.
        intensity = "moderate"
        if avg_hr:
            frac = avg_hr / 185.0
            if frac < 0.70:
                intensity = "easy"
            elif frac < 0.80:
                intensity = "moderate"
            elif frac < 0.88:
                intensity = "hard"
            else:
                intensity = "max"
        elif duration_s > 5400:
            intensity = "easy"

        return {
            # Garmin's activity endpoints do not agree on this field name, and
            # the paged one has been observed omitting it entirely. A missing
            # id reaches Go as 0, which bypassed deduplication: the backfill
            # stored activities with real ids, then every nightly sync
            # re-inserted the same sessions without them — one extra copy per
            # run, so a week-old session ended up stored three times.
            #
            # Search rather than guess: any key that looks like an activity id
            # and holds a plausible value wins. Naming this exhaustively has
            # failed twice.
            "garmin_activity_id": GarminClient._activity_id(a),
            "name": a.get("activityName") or type_key.replace("_", " ").title(),
            "sport": sport,
            "sub_sport": type_key,
            "start_time": a.get("startTimeLocal"),
            "duration_s": duration_s,
            "distance_m": float(a.get("distance") or 0),
            "elevation_gain_m": float(a.get("elevationGain") or 0),
            "avg_hr": int(avg_hr) if avg_hr else None,
            "max_hr": int(max_hr) if max_hr else None,
            "avg_power": int(a.get("avgPower")) if a.get("avgPower") else None,
            "np": int(a.get("normPower")) if a.get("normPower") else None,
            "calories": int(a.get("calories") or 0) or None,
            "intensity": intensity,
            "raw": a,
        }
