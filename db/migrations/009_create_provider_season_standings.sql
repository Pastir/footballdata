-- 009_create_provider_season_standings.sql
-- Создание витрины актуальной турнирной таблицы сезона (provider_season_standings),
-- обновляемой как из /v3/football/standings/seasons/{seasonID}, так и в реальном времени
-- из /v3/football/standings/live/leagues/{leagueID}, без перезаписи потурового архива provider_standings.

CREATE TABLE IF NOT EXISTS provider_season_standings (
    season_id        INTEGER NOT NULL REFERENCES provider_seasons(id) ON UPDATE CASCADE ON DELETE CASCADE,
    participant_id   INTEGER NOT NULL REFERENCES provider_teams(id) ON UPDATE CASCADE ON DELETE CASCADE,
    provider_id      BIGINT,
    sport_id         INTEGER,
    league_id        INTEGER NOT NULL REFERENCES provider_leagues(id) ON UPDATE CASCADE ON DELETE CASCADE,
    stage_id         BIGINT,
    group_id         INTEGER,
    round_id         INTEGER,
    position         INTEGER NOT NULL,
    result           TEXT,
    points           INTEGER NOT NULL DEFAULT 0,
    played           INTEGER NOT NULL DEFAULT 0,
    wins             INTEGER NOT NULL DEFAULT 0,
    draws            INTEGER NOT NULL DEFAULT 0,
    lost             INTEGER NOT NULL DEFAULT 0,
    scored           INTEGER NOT NULL DEFAULT 0,
    conceded         INTEGER NOT NULL DEFAULT 0,
    goal_difference  INTEGER NOT NULL DEFAULT 0,
    standing_rule_id INTEGER,
    source           VARCHAR(20) NOT NULL DEFAULT 'season',
    details          JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (season_id, participant_id)
);

CREATE INDEX IF NOT EXISTS idx_pss_league_season_pos
    ON provider_season_standings (league_id, season_id, position);

INSERT INTO provider_endpoints (provider_id, endpoint, name, task_name, additional, update_frequency, cycle)
SELECT 2,
       'https://api.sportmonks.com/v3/football/standings/seasons/{seasonID}',
       'standings.seasons',
       'upsertStandingsSeasons',
       '{"include": "rule;details;group"}'::jsonb,
       3600,
       'seasons'
WHERE NOT EXISTS (
    SELECT 1 FROM provider_endpoints WHERE provider_id = 2 AND task_name = 'upsertStandingsSeasons'
);

UPDATE provider_endpoints
SET additional = '{"include": "rule;details;group"}'::jsonb,
    cycle      = 'seasons'
WHERE provider_id = 2 AND task_name = 'upsertStandingsSeasons';
