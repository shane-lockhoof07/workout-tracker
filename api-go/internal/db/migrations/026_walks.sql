-- Garmin's walks were stored as hikes, and scored as them. A sync corrects the
-- recent ones; this corrects the rest.
--
-- Load is minutes times the sport's cost, so each part is scaled by the walk's
-- cost over the hike's (sportProfiles in load.go), which keeps the intensity
-- and climb it was scored with. contrib is worked out from that as ScoreContrib
-- does. The release before this one reads "walk" as it reads any sport it does
-- not know.
UPDATE activities a SET sport = 'walk',
    vectors = jsonb_build_object(
        'aerobic_load', v.aer, 'neuromuscular', v.neu,
        'structural_lower', COALESCE((a.vectors->>'structural_lower')::float8, 0) * 0.15 / 0.65,
        'structural_upper', COALESCE((a.vectors->>'structural_upper')::float8, 0) * 0.01 / 0.05,
        'metabolic_strain', COALESCE((a.vectors->>'metabolic_strain')::float8, 0) * 0.03 / 0.10),
    contrib = jsonb_build_object(
        'run', (v.aer + 0.6 * v.neu) * 0.20, 'bike', (v.aer + 0.6 * v.neu) * 0.15,
        'swim', (v.aer + 0.6 * v.neu) * 0.05, 'ruck', (v.aer + 0.6 * v.neu) * 0.40,
        'strength', (v.aer + 0.6 * v.neu) * 0.05)
FROM (SELECT user_id, id,
        COALESCE((vectors->>'aerobic_load')::float8, 0) * 0.20 / 0.60 AS aer,
        COALESCE((vectors->>'neuromuscular')::float8, 0) * 0.02 / 0.10 AS neu
      FROM activities) v
WHERE v.user_id = a.user_id AND v.id = a.id AND a.sport = 'hike'
  AND lower(a.sub_sport) IN ('walking', 'indoor_walking', 'casual_walking', 'speed_walking')
  -- One with a pack weight was called a ruck or a hike by the athlete.
  AND COALESCE(a.pack_weight_kg, 0) = 0;
