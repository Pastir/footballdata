package analytics

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v4/pgxpool"
)

// GetCurrentStandings возвращает полную турнирную таблицу со всей статистикой (W/D/L/GF/GA/GD),
// формой последних 5 матчей, динамикой позиций (trend) и правилами зон.
// Для актуального/будущего тура текущего сезона читает эталонную витрину provider_season_standings
// (синхронизируемую по сезону и в live-режиме); для архивных туров читает потуровый срез provider_standings.
func GetCurrentStandings(ctx context.Context, pool *pgxpool.Pool, info *LeagueSeasonInfo) ([]Standing, error) {
	if info == nil {
		return nil, fmt.Errorf("GetCurrentStandings: info is nil")
	}

	locale := "ru"
	if info.Locale != "" {
		locale = info.Locale
	}

	if !info.ArchiveSnapshot {
		rows, err := getSeasonCurrentStandings(ctx, pool, info, locale)
		if err == nil && len(rows) > 0 {
			return rows, nil
		}
	}

	return getRoundSnapshotStandings(ctx, pool, info, locale)
}

func getSeasonCurrentStandings(ctx context.Context, pool *pgxpool.Pool, info *LeagueSeasonInfo, locale string) ([]Standing, error) {
	const query = `
WITH neighbor AS (
    SELECT
        COALESCE(nr.last_round_id, 0) AS last_round_id,
        COALESCE(nr.prev_round_id, 0) AS prev_round_id
    FROM (SELECT 1) dummy
    LEFT JOIN LATERAL get_neighbor_rounds($1) nr ON true
),
played_bounds AS (
    SELECT
        nb.last_round_id,
        nb.prev_round_id,
        COALESCE((SELECT MAX(pss_m.played) FROM provider_season_standings pss_m WHERE pss_m.season_id = $1), 0) AS cur_max_played,
        COALESCE((
            SELECT MAX(psd.value::int)
            FROM provider_standings ps_last
            JOIN provider_standings_details psd ON psd.standing_id = ps_last.id AND psd.type_id = 129
            WHERE ps_last.season_id = $1 AND ps_last.round_id = nb.last_round_id
        ), 0) AS last_max_played
    FROM neighbor nb
),
trend_baseline AS (
    SELECT
        CASE
            WHEN pb.last_round_id > 0 AND pb.cur_max_played > pb.last_max_played
                THEN pb.last_round_id
            ELSE COALESCE(NULLIF($2::int, 0), pb.prev_round_id)
        END AS baseline_round_id
    FROM played_bounds pb
),
form AS (
    SELECT f.participant_id, f.form
    FROM get_form_5last_rounds($1, (CURRENT_DATE + INTERVAL '2 days')::date) AS f
)
SELECT COALESCE(NULLIF(pss.provider_id, 0), (pss.season_id::bigint * 1000000 + pss.participant_id::bigint)) AS id,
       pss.position,
       COALESCE(ps_prev.position - pss.position, 0) AS trend,
       pss.participant_id,
       COALESCE(
           NULLIF(pt.locale->$3->>'short', ''),
           NULLIF(pt.locale->$3->>'long', ''),
           pt.name
       ) AS name,
       COALESCE(pt.image_path, '') AS image_path,
       COALESCE(rule_match.rule_id, pss.standing_rule_id, 0) AS standing_rule_id,
       COALESCE(psr.name, '') AS standings_position_rules_name,
       COALESCE(psr.developer_name, '') AS standings_position_rules_dev_name,
       COALESCE(form.form, '') AS form,
       pss.played,
       pss.wins,
       pss.draws,
       pss.lost,
       pss.scored,
       pss.conceded,
       pss.goal_difference,
       pss.points
FROM provider_season_standings pss
JOIN provider_teams pt ON pt.id = pss.participant_id
CROSS JOIN trend_baseline tb
LEFT JOIN form ON form.participant_id = pss.participant_id
LEFT JOIN provider_standings ps_prev
       ON ps_prev.participant_id = pss.participant_id
      AND ps_prev.season_id = pss.season_id
      AND ps_prev.round_id = tb.baseline_round_id
LEFT JOIN LATERAL (
    SELECT pspr.id AS rule_id, pspr.type_id
    FROM provider_standings_position_rules pspr
    WHERE (
        pss.source = 'season' AND pspr.id = pss.standing_rule_id
    ) OR (
        pspr.model_type = 'stage'
        AND pspr.model_id = pss.stage_id
        AND pspr.position = pss.position
    ) OR (
        pspr.id = pss.standing_rule_id
    )
    ORDER BY
        CASE
            WHEN pss.source = 'season' AND pspr.id = pss.standing_rule_id THEN 1
            WHEN pspr.model_type = 'stage' AND pspr.model_id = pss.stage_id AND pspr.position = pss.position THEN 2
            ELSE 3
        END ASC
    LIMIT 1
) rule_match ON TRUE
LEFT JOIN provider_types psr ON (psr.id = rule_match.type_id AND psr.model_type = 'standing_rule')
WHERE pss.season_id = $1
ORDER BY pss.position ASC;`

	rows, err := pool.Query(ctx, query, info.SeasonID, info.PrevRoundID, locale)
	if err != nil {
		return nil, fmt.Errorf("getSeasonCurrentStandings query: %w", err)
	}
	defer rows.Close()

	var result []Standing
	for rows.Next() {
		var r Standing
		if err = rows.Scan(
			&r.ID, &r.Position, &r.Trend, &r.TeamID, &r.TeamName,
			&r.TeamLogoURL, &r.StandingRuleID, &r.Rule, &r.RuleDevName,
			&r.Form, &r.Played, &r.Won, &r.Drawn, &r.Lost,
			&r.GF, &r.GA, &r.GD, &r.Points,
		); err != nil {
			return nil, fmt.Errorf("getSeasonCurrentStandings scan: %w", err)
		}
		result = append(result, r)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("getSeasonCurrentStandings rows: %w", err)
	}
	return result, nil
}

func getRoundSnapshotStandings(ctx context.Context, pool *pgxpool.Pool, info *LeagueSeasonInfo, locale string) ([]Standing, error) {
	query := `WITH next_round AS (
    SELECT *
    FROM get_neighbor_rounds($1)
),
round_validity AS (
    SELECT
        nr.*,
        (
            $2::int > 0 AND (
                COALESCE((SELECT finished FROM provider_rounds WHERE id = $2::int), false) = true
                OR COALESCE((
                    SELECT MAX(psd.value::int)
                    FROM provider_standings ps_chk
                    JOIN provider_standings_details psd ON psd.standing_id = ps_chk.id AND psd.type_id = 129
                    WHERE ps_chk.season_id = nr.season_id AND ps_chk.round_id = $2::int
                ), 0) >= GREATEST(1, COALESCE((
                    SELECT MAX(psd.value::int)
                    FROM provider_standings ps_last
                    JOIN provider_standings_details psd ON psd.standing_id = ps_last.id AND psd.type_id = 129
                    WHERE ps_last.season_id = nr.season_id AND ps_last.round_id = nr.last_round_id
                ), 0))
            )
        ) AS is_valid_target
    FROM next_round nr
),
effective_round AS (
    SELECT 
        CASE 
            WHEN rv.is_valid_target THEN $2::int 
            ELSE rv.last_round_id 
        END AS target_round_id,
        CASE
            WHEN rv.is_valid_target
                THEN (CASE WHEN $3::int > 0 THEN $3::int ELSE (SELECT id FROM provider_rounds pr2 WHERE pr2.season_id = rv.season_id AND pr2.name::int < (SELECT name::int FROM provider_rounds WHERE id = $2::int) ORDER BY pr2.name::int DESC LIMIT 1) END)
            ELSE (CASE WHEN $3::int > 0 THEN $3::int ELSE rv.prev_round_id END)
        END AS prev_round_id
    FROM round_validity rv
),
target_cutoff AS (
    SELECT 
        COALESCE(
            (SELECT (pr.ending_at + INTERVAL '1 day')::date FROM provider_rounds pr WHERE pr.id = (SELECT target_round_id FROM effective_round)),
            (CURRENT_DATE + INTERVAL '1 day')::date
        ) AS cutoff_date
),
form AS (
    SELECT
        f.participant_id,
        f.form,
        f.rounds AS form_rounds,
        er.target_round_id,
        er.prev_round_id,
        nr.league_id,
        nr.season_id
    FROM next_round AS nr
    CROSS JOIN effective_round AS er
    CROSS JOIN target_cutoff AS tc
    CROSS JOIN LATERAL get_form_5last_rounds(nr.season_id, tc.cutoff_date) AS f
)
SELECT ps.id,
       ps.position,
       COALESCE(ps_prev.position - ps.position, 0) AS trend,
       ps.participant_id,
       COALESCE(
           NULLIF(pt.locale->$4->>'short', ''),
           NULLIF(pt.locale->$4->>'long', ''),
           pt.name
       ) AS name,
       COALESCE(pt.image_path, '') AS image_path,
       COALESCE(ps.standing_rule_id, 0) AS standing_rule_id,
       COALESCE(psr.name, '') AS standings_position_rules_name,
       COALESCE(psr.developer_name, '') AS standings_position_rules_dev_name,
       form.form,
       COALESCE((details.details -> 'OVERALL_MATCHES' ->> 'value')::int, 0)         AS played,
       COALESCE((details.details -> 'OVERALL_WINS' ->> 'value')::int, 0)            AS wins,
       COALESCE((details.details -> 'OVERALL_DRAWS' ->> 'value')::int, 0)           AS draws,
       COALESCE((details.details -> 'OVERALL_LOST' ->> 'value')::int, 0)            AS lost,
       COALESCE((details.details -> 'OVERALL_SCORED' ->> 'value')::int, 0)          AS scored,
       COALESCE((details.details -> 'OVERALL_CONCEDED' ->> 'value')::int, 0)        AS conceded,
       COALESCE((details.details -> 'OVERALL_GOAL_DIFFERENCE' ->> 'value')::int, 0) AS goal_difference,
       COALESCE((details.details -> 'TOTAL_POINTS' ->> 'value')::int, ps.points)    AS points
FROM provider_standings ps
         JOIN provider_teams pt ON pt.id = ps.participant_id
         LEFT JOIN provider_standings_position_rules AS pspr ON (pspr.id = ps.standing_rule_id)
         LEFT JOIN provider_types psr ON (psr.id = pspr.type_id AND psr.model_type = 'standing_rule')
         LEFT JOIN form ON (form.participant_id = ps.participant_id)
         LEFT JOIN provider_standings AS ps_prev 
                ON (ps_prev.participant_id = ps.participant_id 
                    AND ps_prev.season_id = form.season_id 
                    AND ps_prev.round_id = form.prev_round_id)
         LEFT JOIN LATERAL (
    SELECT jsonb_object_agg(
                   provider_types.developer_name,
                   jsonb_build_object(
                           'type_id', psd_d.type_id,
                           'value', psd_d.value
                   )
           ) AS details
    FROM provider_standings_details psd_d
             LEFT JOIN provider_types ON (psd_d.type_id = provider_types.id)
    WHERE type_id IN (129, 130, 131, 132, 133, 134, 179, 187)
      AND psd_d.standing_id = ps.id
    ) AS details ON TRUE
WHERE ps.league_id = form.league_id
  AND ps.season_id = form.season_id
  AND ps.round_id = form.target_round_id
ORDER BY ps.position;`

	rows, err := pool.Query(ctx, query,
		info.SeasonID,
		info.CurrRoundID,
		info.PrevRoundID,
		locale,
	)
	if err != nil {
		return nil, fmt.Errorf("GetCurrentStandings query: %w", err)
	}
	defer rows.Close()

	var result []Standing
	for rows.Next() {
		var r Standing
		if err = rows.Scan(
			&r.ID, &r.Position, &r.Trend, &r.TeamID, &r.TeamName,
			&r.TeamLogoURL, &r.StandingRuleID, &r.Rule, &r.RuleDevName,
			&r.Form, &r.Played, &r.Won, &r.Drawn, &r.Lost,
			&r.GF, &r.GA, &r.GD, &r.Points,
		); err != nil {
			return nil, fmt.Errorf("GetCurrentStandings scan: %w", err)
		}
		result = append(result, r)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("GetCurrentStandings rows: %w", err)
	}
	return result, nil
}

// ZoneFromDeveloperName маппирует developer_name из provider_standings_rules → CSS zone class.
func ZoneFromDeveloperName(developerName string) string {
	dn := strings.ToUpper(developerName)
	switch {
	case strings.Contains(dn, "CHAMPION"):
		return "ucl"
	case strings.Contains(dn, "EUROPA"):
		return "uel"
	case strings.Contains(dn, "CONFERENCE"):
		return "uecl"
	case strings.Contains(dn, "RELEGAT"):
		return "relegation"
	default:
		return ""
	}
}

// GetKeyStats возвращает 3 карточки Key Stats: Most Goals / Best Defence / Best GD.
func GetKeyStats(rows []Standing, details ...map[int64]StandingDetails) []StatCard {
	if len(rows) == 0 {
		return nil
	}

	var dMap map[int64]StandingDetails
	if len(details) > 0 && details[0] != nil {
		dMap = details[0]
	}

	findBest := func(label string, f func(Standing) int, higher bool) StatCard {
		var bestTeam string
		bestVal := 0
		first := true
		for _, r := range rows {
			v := f(r)
			if first || (higher && v > bestVal) || (!higher && v < bestVal) {
				bestVal = v
				bestTeam = r.TeamName
				first = false
			}
		}
		return StatCard{Label: label, Team: bestTeam, Value: fmt.Sprintf("%d", bestVal)}
	}

	getGF := func(r Standing) int {
		if d, ok := dMap[r.ID]; ok && d.GF != 0 {
			return d.GF
		}
		return r.GF
	}
	getGA := func(r Standing) int {
		if d, ok := dMap[r.ID]; ok && d.GA != 0 {
			return d.GA
		}
		return r.GA
	}
	getGD := func(r Standing) int {
		if d, ok := dMap[r.ID]; ok && d.GD != 0 {
			return d.GD
		}
		return r.GD
	}

	return []StatCard{
		findBest("Most Goals", getGF, true),
		findBest("Best Defence", getGA, false),
		findBest("Best Goal Diff", getGD, true),
	}
}

// BuildInsight формирует детерминированный аналитический вывод из данных таблицы.
func BuildInsight(rows []Standing, details ...map[int64]StandingDetails) string {
	if len(rows) == 0 {
		return ""
	}

	var dMap map[int64]StandingDetails
	if len(details) > 0 && details[0] != nil {
		dMap = details[0]
	}

	leader := rows[0]

	bestAttackTeam := rows[0].TeamName
	bestAttackGF := 0
	bestDefenceTeam := rows[0].TeamName
	bestDefenceGA := -1

	for _, r := range rows {
		gf := r.GF
		ga := r.GA
		if d, ok := dMap[r.ID]; ok {
			gf = d.GF
			ga = d.GA
		}

		if gf > bestAttackGF {
			bestAttackGF = gf
			bestAttackTeam = r.TeamName
		}
		if bestDefenceGA < 0 || ga < bestDefenceGA {
			bestDefenceGA = ga
			bestDefenceTeam = r.TeamName
		}
	}

	leaderGF := leader.GF
	leaderGA := leader.GA
	if d, ok := dMap[leader.ID]; ok {
		leaderGF = d.GF
		leaderGA = d.GA
	}

	if bestAttackTeam == bestDefenceTeam {
		return fmt.Sprintf(
			"%s leads the table with %d pts, dominating both attack (%d goals) and defence (%d conceded).",
			leader.TeamName, leader.Points,
			leaderGF, leaderGA,
		)
	}

	return fmt.Sprintf(
		"%s leads with %d pts. %s has the best attack (%d goals scored), %s the best defence (%d conceded).",
		leader.TeamName, leader.Points,
		bestAttackTeam, bestAttackGF,
		bestDefenceTeam, bestDefenceGA,
	)
}
