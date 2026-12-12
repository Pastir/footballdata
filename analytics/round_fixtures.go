package analytics

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v4/pgxpool"
)

// NextRoundMatch содержит полные данные одного матча предстоящего тура.
type NextRoundMatch struct {
	LeagueID   int
	FixtureID  int64
	LeagueName string
	SeasonID   int
	SeasonName string
	RoundID    int
	RoundName  string

	FixtureStart time.Time
	RoundStart   time.Time
	RoundEnd     time.Time

	VenueID   *int
	VenueName *string

	CountryID   int
	CountryName string

	TeamHomeID         int64
	TeamHomeName       string
	TeamHomeLogo       string
	FormHome           []string
	PositionHome       *int
	RulePositionHome   *string
	PointsHome         *int
	OverallMatchesHome *int

	TeamAwayID       int64
	TeamAwayName     string
	TeamAwayLogo     string
	FormAway         []string
	PositionAway     *int
	RulePositionAway *string
	PointsAway       *int
	MatchesAway      *int

	StateShort    *string
	OddsHome      string
	OddsDraw      string
	OddsAway      string
	BookmakerName string
	IsRival       bool
}

// GetNextRoundFixtures выбирает из БД все матчи следующего тура лиги
// с формой, позициями и коэффициентами.
func GetNextRoundFixtures(ctx context.Context, pool *pgxpool.Pool, info *LeagueSeasonInfo) ([]NextRoundMatch, error) {
	if pool == nil {
		return nil, fmt.Errorf("database pool is not initialized")
	}

	query := `WITH raw_nr AS (
     SELECT *
     FROM get_neighbor_rounds($1)
), fallback_next AS (
     SELECT pr.id AS round_id,
            pr.name AS round_name,
            pr.starting_at AS starting_at,
            pr.ending_at AS ending_at
     FROM provider_rounds pr
     WHERE pr.season_id = $1
       AND (
           SELECT COUNT(*)
           FROM provider_fixtures pf_chk
           WHERE pf_chk.round_id = pr.id
             AND pf_chk.state_id IN (1, 13, 26)
             AND pf_chk.starting_at > ((NOW() AT TIME ZONE 'UTC') - INTERVAL '2 hours')
       ) >= 5
     ORDER BY pr.name::int ASC
     LIMIT 1
), next_round AS (
     SELECT COALESCE(nr.season_id, $1) AS season_id,
            COALESCE(nr.league_id, (SELECT league_id FROM provider_seasons WHERE id = $1)) AS league_id,
            CASE
                WHEN nr.next_round_id IS NOT NULL AND NOT EXISTS (
                    SELECT 1 FROM provider_fixtures pf_ns
                    WHERE pf_ns.round_id = nr.next_round_id AND pf_ns.state_id IN (1, 13, 26)
                ) AND fn.round_id IS NOT NULL THEN nr.next_round_id
                ELSE nr.last_round_id
            END AS last_round_id,
            nr.prev_round_id,
            CASE
                WHEN $3::int > 0 AND EXISTS (
                    SELECT 1 FROM provider_fixtures pf_ov
                    WHERE pf_ov.round_id = $3::int AND pf_ov.state_id IN (1, 13, 26)
                ) THEN $3::int
                WHEN nr.next_round_id IS NOT NULL AND EXISTS (
                    SELECT 1 FROM provider_fixtures pf_ns
                    WHERE pf_ns.round_id = nr.next_round_id AND pf_ns.state_id IN (1, 13, 26)
                ) THEN nr.next_round_id
                ELSE COALESCE(fn.round_id, nr.next_round_id)
            END AS next_round_id,
            CASE
                WHEN $3::int > 0 AND EXISTS (
                    SELECT 1 FROM provider_fixtures pf_ov
                    WHERE pf_ov.round_id = $3::int AND pf_ov.state_id IN (1, 13, 26)
                ) THEN (SELECT name FROM provider_rounds WHERE id = $3::int)
                WHEN nr.next_round_id IS NOT NULL AND EXISTS (
                    SELECT 1 FROM provider_fixtures pf_ns
                    WHERE pf_ns.round_id = nr.next_round_id AND pf_ns.state_id IN (1, 13, 26)
                ) THEN nr.next_round_name
                ELSE COALESCE(fn.round_name, nr.next_round_name)
            END AS next_round_name,
            CASE
                WHEN nr.next_round_id IS NOT NULL AND EXISTS (
                    SELECT 1 FROM provider_fixtures pf_ns
                    WHERE pf_ns.round_id = nr.next_round_id AND pf_ns.state_id IN (1, 13, 26)
                ) THEN nr.next_round_starting_at
                ELSE COALESCE(fn.starting_at, nr.next_round_starting_at)
            END AS next_round_starting_at,
            CASE
                WHEN nr.next_round_id IS NOT NULL AND EXISTS (
                    SELECT 1 FROM provider_fixtures pf_ns
                    WHERE pf_ns.round_id = nr.next_round_id AND pf_ns.state_id IN (1, 13, 26)
                ) THEN nr.next_round_ending_at
                ELSE COALESCE(fn.ending_at, nr.next_round_ending_at)
            END AS next_round_ending_at
     FROM (SELECT 1) dummy
     LEFT JOIN raw_nr nr ON true
     LEFT JOIN fallback_next fn ON true
), form AS (
    SELECT participant_id,
           nr.league_id,
           nr.season_id,
           form,
           rounds,
           nr.last_round_id AS last_round_id,
           nr.prev_round_id AS prev_round_id
    FROM next_round AS nr
        CROSS JOIN LATERAL get_form_5last_rounds(nr.season_id, nr.next_round_starting_at)
), position AS (
    SELECT form.participant_id
           , form.form
           , form.last_round_id
           , COALESCE(pss.position, psr.position) AS position
           , COALESCE(pss.standing_rule_id, psr.standing_rule_id) AS standing_rule_id
           , pty.name
           , COALESCE(pss.points, psr.points) AS points
           , COALESCE(pss.played, psd.value) AS overall_matches
    FROM form
    LEFT JOIN provider_season_standings AS pss ON (pss.season_id = form.season_id AND pss.participant_id = form.participant_id)
    LEFT JOIN provider_standings AS psr ON (psr.round_id = form.last_round_id AND psr.participant_id = form.participant_id)
    LEFT JOIN provider_standings_position_rules AS psru ON (psru.id = COALESCE(pss.standing_rule_id, psr.standing_rule_id))
    LEFT JOIN provider_types AS pty ON (psru.type_id = pty.id)
    LEFT JOIN provider_standings_details AS psd ON (psr.id = psd.standing_id AND psd.type_id = 129)
)  SELECT pl.id AS league_id
          , pf.id AS fixture_id
          , pl.name AS league_name
          , ps.id AS season_id
          , ps.name AS season_name
          , pf.round_id
          , nr.next_round_name AS round_name
          , pf.starting_at AS fixture_start
          , nr.next_round_starting_at AS round_start
          , nr.next_round_ending_at AS round_end
          , pf.venue_id
          , pv.name AS venue_name
          , COALESCE(pl.country_id, 0) AS country_id
          , pc.name AS country_name
          , COALESCE(fh.participant_id, 0) AS team_home_id
          , COALESCE(
                NULLIF(pth.locale->$2->>'short', ''),
                NULLIF(pth.locale->$2->>'long', ''),
                pth.name,
                'TBD'
            ) AS team_home_name
          , COALESCE(pth.image_path, '') AS team_home_logo
          , formh.form AS form_home
          , posh.position AS position_home
          , posh.name AS rule_position_home
          , posh.points AS points_home
          , posh.overall_matches AS overall_matches_home
          , COALESCE(fa.participant_id, 0) AS team_away_id
          , COALESCE(
                NULLIF(pta.locale->$2->>'short', ''),
                NULLIF(pta.locale->$2->>'long', ''),
                pta.name,
                'TBD'
            ) AS team_away_name
          , COALESCE(pta.image_path, '') AS team_away_logo
          , forma.form AS form_away
          , posa.position AS position_away
          , posa.name AS rule_position_away
          , posa.points AS points_away
          , posa.overall_matches AS overall_matches_away
          , COALESCE(pst.short_name, 'NS') AS state_short
          , odds.odds_data
          , odds.bookmaker_name
          , CASE WHEN rivals.fixture_id NOTNULL THEN TRUE ELSE FALSE END AS rivals
    FROM provider_fixtures AS pf
    CROSS JOIN next_round AS nr
    LEFT JOIN provider_leagues AS pl ON (pf.league_id = pl.id)
    LEFT JOIN provider_states AS pst ON (pst.id = pf.state_id)
    LEFT JOIN provider_fixtures_participants AS fh ON (fh.fixture_id = pf.id AND fh.location = 'home')
    LEFT JOIN provider_teams AS pth ON (pth.id = fh.participant_id)
    LEFT JOIN provider_fixtures_participants AS fa ON (fa.fixture_id = pf.id AND fa.location = 'away')
    LEFT JOIN provider_teams AS pta ON (pta.id = fa.participant_id)
    LEFT JOIN provider_seasons AS ps ON (pf.season_id = ps.id)
    LEFT JOIN provider_venues AS pv ON (pv.id = pf.venue_id)
    LEFT JOIN provider_countries AS pc ON (pc.id = pl.country_id)
    LEFT JOIN form AS forma ON (fa.participant_id = forma.participant_id)
    LEFT JOIN form AS formh ON (fh.participant_id = formh.participant_id)
    LEFT JOIN position AS posa ON (posa.participant_id = pta.id)
    LEFT JOIN position AS posh ON (posh.participant_id = pth.id)
    LEFT JOIN LATERAL (
        SELECT po.market_id
               , po.bookmaker_id
               , pm.name AS market_name
               , jsonb_object_agg(
                     po.label,
                     jsonb_build_object(
                         'value', po.value,
                         'original_label', CASE WHEN po.original_label = 'Draw' THEN 'X' ELSE po.original_label END
                     )
                 ) AS odds_data
               , pb.name AS bookmaker_name
        FROM provider_odds AS po
        LEFT JOIN provider_markets AS pm ON(po.market_id = pm.id)
        LEFT JOIN provider_bookmakers AS pb ON(po.bookmaker_id = pb.id)
        WHERE po.market_id = 1 
          AND po.bookmaker_id = COALESCE(
              (SELECT po_sub.bookmaker_id FROM provider_odds po_sub WHERE po_sub.fixture_id = pf.id AND po_sub.market_id = 1 ORDER BY (po_sub.bookmaker_id = 2) DESC, po_sub.bookmaker_id ASC LIMIT 1),
              2
          )
          AND po.fixture_id = pf.id
        GROUP BY po.market_id,
                 po.bookmaker_id,
                 pm.name,
                 pb.name
    ) AS odds ON TRUE
    LEFT JOIN LATERAL (
        SELECT DISTINCT pfl.id AS fixture_id
        FROM provider_fixtures AS pfl
             JOIN provider_fixtures_participants AS pfpl ON pfl.id = pfpl.fixture_id
             JOIN provider_rivals AS prl ON pfpl.participant_id = prl.team_id
        WHERE pfl.round_id = pf.round_id
        GROUP BY pfl.id, prl.rival_id
        HAVING COUNT(DISTINCT pfpl.participant_id) > 1
    ) AS rivals ON (rivals.fixture_id = pf.id)
WHERE pf.league_id = nr.league_id AND ps.is_current AND pf.round_id = nr.next_round_id
ORDER BY pf.starting_at ASC`

	locale := "ru"
	overrideRoundID := 0
	if info != nil {
		if info.Locale != "" {
			locale = info.Locale
		}
		overrideRoundID = info.NextRoundID
	}
	rows, err := pool.Query(ctx, query, info.SeasonID, locale, overrideRoundID)
	if err != nil {
		return nil, fmt.Errorf("GetNextRoundFixtures: %w", err)
	}
	defer rows.Close()

	var matches []NextRoundMatch
	for rows.Next() {
		var m NextRoundMatch
		var rawOdds []byte
		var bookmakerName *string

		if err := rows.Scan(
			&m.LeagueID,
			&m.FixtureID,
			&m.LeagueName,
			&m.SeasonID,
			&m.SeasonName,
			&m.RoundID,
			&m.RoundName,
			&m.FixtureStart,
			&m.RoundStart,
			&m.RoundEnd,
			&m.VenueID,
			&m.VenueName,
			&m.CountryID,
			&m.CountryName,
			&m.TeamHomeID,
			&m.TeamHomeName,
			&m.TeamHomeLogo,
			&m.FormHome,
			&m.PositionHome,
			&m.RulePositionHome,
			&m.PointsHome,
			&m.OverallMatchesHome,
			&m.TeamAwayID,
			&m.TeamAwayName,
			&m.TeamAwayLogo,
			&m.FormAway,
			&m.PositionAway,
			&m.RulePositionAway,
			&m.PointsAway,
			&m.MatchesAway,
			&m.StateShort,
			&rawOdds,
			&bookmakerName,
			&m.IsRival,
		); err != nil {
			return nil, fmt.Errorf("GetNextRoundFixtures scan: %w", err)
		}

		if bookmakerName != nil && *bookmakerName != "" {
			m.BookmakerName = *bookmakerName
		}

		if len(rawOdds) > 0 && string(rawOdds) != "null" {
			type oddItem struct {
				Value         string `json:"value"`
				OriginalLabel string `json:"original_label"`
			}
			var oddsMap map[string]oddItem
			if err := json.Unmarshal(rawOdds, &oddsMap); err == nil {
				for label, item := range oddsMap {
					lbl := strings.ToLower(label)
					orig := strings.ToLower(item.OriginalLabel)
					if lbl == "home" || lbl == "1" || orig == "1" {
						m.OddsHome = item.Value
					} else if lbl == "draw" || lbl == "x" || orig == "x" {
						m.OddsDraw = item.Value
					} else if lbl == "away" || lbl == "2" || orig == "2" {
						m.OddsAway = item.Value
					}
				}
			}
		}

		matches = append(matches, m)
	}

	return matches, rows.Err()
}

// UpcomingRoundCandidate описывает ближайший полноценный предстоящий тур лиги (без зависимости от флага finished).
type UpcomingRoundCandidate struct {
	LeagueID             int
	LeagueName           string
	SeasonID             int
	RoundID              int
	RoundName            string
	UpcomingMatches      int
	FirstKickoff         time.Time
	PrevRoundLastKickoff *time.Time
}

// GetUpcomingFullRoundCandidate находит ближайший полноценный тур (>= 5 неначавшихся матчей в окне 96ч)
// для указанной лиги напрямую по таблице provider_fixtures.
func GetUpcomingFullRoundCandidate(ctx context.Context, pool *pgxpool.Pool, leagueID int, now time.Time) (*UpcomingRoundCandidate, error) {
	if pool == nil {
		return nil, fmt.Errorf("database pool is not initialized")
	}

	query := `
WITH cur_season AS (
    SELECT pl.id AS league_id, pl.name AS league_name, ps.id AS season_id
    FROM provider_leagues pl
    JOIN provider_seasons ps ON ps.league_id = pl.id AND ps.is_current = true
    WHERE pl.id = $1
    LIMIT 1
),
cand_round AS (
    SELECT cs.league_id,
           cs.league_name,
           cs.season_id,
           pr.id AS round_id,
           pr.name AS round_name,
           pr.name::int AS round_num,
           COUNT(pf.id) FILTER (
               WHERE pf.state_id IN (1, 13, 26)
                 AND pf.starting_at BETWEEN $2::timestamp AND ($2::timestamp + INTERVAL '108 hours')
           ) AS ns_in_window,
           MIN(pf.starting_at) FILTER (WHERE pf.state_id IN (1, 13, 26)) AS first_ns_kickoff,
           COUNT(pf.id) FILTER (
               WHERE pf.state_id IN (2, 3, 4, 5, 6, 7, 8, 9, 14, 17, 21, 22, 23, 25)
                 AND pf.starting_at >= ($2::timestamp - INTERVAL '48 hours')
           ) AS already_started_recent
    FROM cur_season cs
    JOIN provider_rounds pr ON pr.season_id = cs.season_id
    JOIN provider_fixtures pf ON pf.round_id = pr.id
    GROUP BY cs.league_id, cs.league_name, cs.season_id, pr.id, pr.name
    HAVING COUNT(pf.id) FILTER (
               WHERE pf.state_id IN (1, 13, 26)
                 AND pf.starting_at BETWEEN $2::timestamp AND ($2::timestamp + INTERVAL '108 hours')
           ) >= 5
       AND COUNT(pf.id) FILTER (
               WHERE pf.state_id IN (2, 3, 4, 5, 6, 7, 8, 9, 14, 17, 21, 22, 23, 25)
                 AND pf.starting_at >= ($2::timestamp - INTERVAL '48 hours')
           ) = 0
    ORDER BY pr.name::int ASC
    LIMIT 1
)
SELECT cr.league_id,
       cr.league_name,
       cr.season_id,
       cr.round_id,
       cr.round_name,
       cr.ns_in_window,
       cr.first_ns_kickoff,
       (
           SELECT MAX(pf_prev.starting_at)
           FROM provider_rounds pr_prev
           JOIN provider_fixtures pf_prev ON pf_prev.round_id = pr_prev.id
           WHERE pr_prev.season_id = cr.season_id
             AND pr_prev.name::int < cr.round_num
             AND pf_prev.state_id IN (5, 7, 8, 14, 17)
       ) AS prev_last_kickoff
FROM cand_round cr;
`

	nowUTC := now.UTC()
	var c UpcomingRoundCandidate
	err := pool.QueryRow(ctx, query, leagueID, nowUTC).Scan(
		&c.LeagueID,
		&c.LeagueName,
		&c.SeasonID,
		&c.RoundID,
		&c.RoundName,
		&c.UpcomingMatches,
		&c.FirstKickoff,
		&c.PrevRoundLastKickoff,
	)
	if err != nil {
		return nil, err
	}
	c.FirstKickoff = time.Date(
		c.FirstKickoff.Year(), c.FirstKickoff.Month(), c.FirstKickoff.Day(),
		c.FirstKickoff.Hour(), c.FirstKickoff.Minute(), c.FirstKickoff.Second(), 0, time.UTC,
	)
	if c.PrevRoundLastKickoff != nil {
		t := time.Date(
			c.PrevRoundLastKickoff.Year(), c.PrevRoundLastKickoff.Month(), c.PrevRoundLastKickoff.Day(),
			c.PrevRoundLastKickoff.Hour(), c.PrevRoundLastKickoff.Minute(), c.PrevRoundLastKickoff.Second(), 0, time.UTC,
		)
		c.PrevRoundLastKickoff = &t
	}
	return &c, nil
}

// RescheduledFixtureItem описывает одиночный вынесенный вперёд или перенесённый из прошлого матч.
type RescheduledFixtureItem struct {
	FixtureID    int64
	LeagueID     int
	LeagueName   string
	SeasonID     int
	RoundID      int
	RoundName    string
	RoundNum     int
	BaselineNum  int
	IsAdvanced   bool // true = вынесен вперёд из будущего тура (напр. 23-й тур при текущем 14-м); false = перенесён из прошлого тура
	FixtureStart time.Time
	TeamHomeID   int64
	TeamHomeName string
	TeamAwayID   int64
	TeamAwayName string
	OddsHome     string
	OddsDraw     string
	OddsAway     string
}

// GetUpcomingRescheduledFixtures находит одиночные вынесенные или перенесённые матчи активных лиг
// в ближайшие 20 часов (когда в текущем окне играется лишь 1..4 матча данного тура, а не весь тур).
func GetUpcomingRescheduledFixtures(ctx context.Context, pool *pgxpool.Pool, leagueIDs []int, now time.Time, locale string) ([]RescheduledFixtureItem, error) {
	if pool == nil {
		return nil, fmt.Errorf("database pool is not initialized")
	}
	if len(leagueIDs) == 0 {
		leagueIDs = []int{8, 564, 384, 82, 301}
	}
	if locale == "" {
		locale = "ru"
	}

	query := `
WITH cur_seasons AS (
    SELECT pl.id AS league_id,
           pl.name AS league_name,
           ps.id AS season_id,
           COALESCE((
               SELECT MAX(pr_b.name::int)
               FROM provider_rounds pr_b
               WHERE pr_b.season_id = ps.id
                 AND (
                     SELECT COUNT(*)
                     FROM provider_fixtures pf_b
                     WHERE pf_b.round_id = pr_b.id
                       AND pf_b.state_id IN (5, 7, 8, 14, 17)
                 ) >= 5
           ), 0) AS baseline_round_num
    FROM provider_leagues pl
    JOIN provider_seasons ps ON ps.league_id = pl.id AND ps.is_current = true
    WHERE pl.id = ANY($1)
),
window_rounds AS (
    SELECT pf.round_id,
           COUNT(*) AS matches_in_window
    FROM provider_fixtures pf
    JOIN cur_seasons cs ON cs.season_id = pf.season_id
    WHERE pf.starting_at BETWEEN ($2::timestamp - INTERVAL '72 hours') AND ($2::timestamp + INTERVAL '72 hours')
      AND pf.state_id NOT IN (10, 11, 12, 15)
    GROUP BY pf.round_id
    HAVING COUNT(*) BETWEEN 1 AND 4
)
SELECT pf.id AS fixture_id,
       cs.league_id,
       cs.league_name,
       cs.season_id,
       pf.round_id,
       pr.name AS round_name,
       pr.name::int AS round_num,
       cs.baseline_round_num,
       pf.starting_at,
       COALESCE(fh.participant_id, 0) AS home_id,
       COALESCE(NULLIF(pth.locale->$3->>'short', ''), NULLIF(pth.locale->$3->>'long', ''), pth.name, 'TBD') AS home_name,
       COALESCE(fa.participant_id, 0) AS away_id,
       COALESCE(NULLIF(pta.locale->$3->>'short', ''), NULLIF(pta.locale->$3->>'long', ''), pta.name, 'TBD') AS away_name,
       odds.odds_data
FROM provider_fixtures pf
JOIN cur_seasons cs ON cs.season_id = pf.season_id
JOIN window_rounds wr ON wr.round_id = pf.round_id
JOIN provider_rounds pr ON pr.id = pf.round_id
LEFT JOIN provider_fixtures_participants fh ON fh.fixture_id = pf.id AND fh.location = 'home'
LEFT JOIN provider_teams pth ON pth.id = fh.participant_id
LEFT JOIN provider_fixtures_participants fa ON fa.fixture_id = pf.id AND fa.location = 'away'
LEFT JOIN provider_teams pta ON pta.id = fa.participant_id
LEFT JOIN LATERAL (
    SELECT jsonb_object_agg(
               po.label,
               jsonb_build_object(
                   'value', po.value,
                   'original_label', CASE WHEN po.original_label = 'Draw' THEN 'X' ELSE po.original_label END
               )
           ) AS odds_data
    FROM provider_odds po
    WHERE po.fixture_id = pf.id
      AND po.market_id = 1
      AND po.bookmaker_id = COALESCE(
          (SELECT po_sub.bookmaker_id FROM provider_odds po_sub WHERE po_sub.fixture_id = pf.id AND po_sub.market_id = 1 ORDER BY (po_sub.bookmaker_id = 2) DESC, po_sub.bookmaker_id ASC LIMIT 1),
          2
      )
) odds ON TRUE
WHERE pf.state_id IN (1, 13, 26)
  AND pf.starting_at BETWEEN $2::timestamp AND ($2::timestamp + INTERVAL '20 hours')
  AND pr.name::int <> (cs.baseline_round_num + 1)
ORDER BY pf.starting_at ASC, cs.league_id ASC;
`

	rows, err := pool.Query(ctx, query, leagueIDs, now.UTC(), locale)
	if err != nil {
		return nil, fmt.Errorf("GetUpcomingRescheduledFixtures: %w", err)
	}
	defer rows.Close()

	var result []RescheduledFixtureItem
	for rows.Next() {
		var it RescheduledFixtureItem
		var rawOdds []byte
		if err := rows.Scan(
			&it.FixtureID,
			&it.LeagueID,
			&it.LeagueName,
			&it.SeasonID,
			&it.RoundID,
			&it.RoundName,
			&it.RoundNum,
			&it.BaselineNum,
			&it.FixtureStart,
			&it.TeamHomeID,
			&it.TeamHomeName,
			&it.TeamAwayID,
			&it.TeamAwayName,
			&rawOdds,
		); err != nil {
			return nil, err
		}
		it.FixtureStart = time.Date(
			it.FixtureStart.Year(), it.FixtureStart.Month(), it.FixtureStart.Day(),
			it.FixtureStart.Hour(), it.FixtureStart.Minute(), it.FixtureStart.Second(), 0, time.UTC,
		)
		it.IsAdvanced = it.RoundNum > it.BaselineNum+1

		if len(rawOdds) > 0 && string(rawOdds) != "null" {
			type oddItem struct {
				Value         string `json:"value"`
				OriginalLabel string `json:"original_label"`
			}
			var oddsMap map[string]oddItem
			if err := json.Unmarshal(rawOdds, &oddsMap); err == nil {
				for label, o := range oddsMap {
					lbl := strings.ToLower(label)
					orig := strings.ToLower(o.OriginalLabel)
					if lbl == "home" || lbl == "1" || orig == "1" {
						it.OddsHome = o.Value
					} else if lbl == "draw" || lbl == "x" || orig == "x" {
						it.OddsDraw = o.Value
					} else if lbl == "away" || lbl == "2" || orig == "2" {
						it.OddsAway = o.Value
					}
				}
			}
		}
		result = append(result, it)
	}

	return result, rows.Err()
}
