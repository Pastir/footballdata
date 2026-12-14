-- 010_create_provider_sidelined.sql
-- Таблицы травм и дисквалификаций Sportmonks v3 (sidelined / sidelinedHistory)
-- и регистрация соответствующих эндпоинтов в provider_endpoints.

CREATE TABLE IF NOT EXISTS provider_sidelined (
    id           INTEGER PRIMARY KEY,
    player_id    INTEGER NOT NULL,
    team_id      INTEGER NOT NULL,
    type_id      INTEGER,
    season_id    INTEGER,
    category     VARCHAR(32),
    start_date   DATE,
    end_date     DATE,
    games_missed INTEGER,
    completed    BOOLEAN NOT NULL DEFAULT FALSE,
    created_at   TIMESTAMP WITHOUT TIME ZONE NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMP WITHOUT TIME ZONE NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_p_sidelined_team_dates
    ON provider_sidelined (team_id, start_date, end_date);

CREATE INDEX IF NOT EXISTS idx_p_sidelined_player_id
    ON provider_sidelined (player_id);

CREATE INDEX IF NOT EXISTS idx_p_sidelined_active
    ON provider_sidelined (team_id, completed)
    WHERE completed = FALSE;

CREATE TABLE IF NOT EXISTS provider_fixtures_sidelined (
    id             INTEGER PRIMARY KEY,
    fixture_id     INTEGER NOT NULL,
    participant_id INTEGER NOT NULL,
    player_id      INTEGER NOT NULL,
    sideline_id    INTEGER NOT NULL,
    type_id        INTEGER,
    created_at     TIMESTAMP WITHOUT TIME ZONE NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMP WITHOUT TIME ZONE NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_p_fixtures_sidelined_fixture
    ON provider_fixtures_sidelined (fixture_id, participant_id);

CREATE INDEX IF NOT EXISTS idx_p_fixtures_sidelined_player
    ON provider_fixtures_sidelined (player_id);

-- Эндпоинт 1: Полная история травм и дисквалификаций по командам выбранных сезонов (seasons,teams)
INSERT INTO provider_endpoints (provider_id, endpoint, name, task_name, additional, update_frequency, cycle)
SELECT 2,
       'https://api.sportmonks.com/v3/football/teams/{teamID}',
       'teamSidelinedHistory',
       'upsertTeamSidelinedHistory',
       '{"include": "sidelinedHistory"}'::jsonb,
       86400,
       'seasons,teams'
WHERE NOT EXISTS (
    SELECT 1 FROM provider_endpoints WHERE provider_id = 2 AND task_name = 'upsertTeamSidelinedHistory'
);

-- Эндпоинт 2: Текущий лазарет конкретных команд (teamsID)
INSERT INTO provider_endpoints (provider_id, endpoint, name, task_name, additional, update_frequency, cycle)
SELECT 2,
       'https://api.sportmonks.com/v3/football/teams/{teamID}',
       'teamSidelined',
       'upsertTeamSidelined',
       '{"include": "sidelined"}'::jsonb,
       21600,
       'teamsID'
WHERE NOT EXISTS (
    SELECT 1 FROM provider_endpoints WHERE provider_id = 2 AND task_name = 'upsertTeamSidelined'
);

-- Эндпоинт 3: Травмы и дисквалификации на матчи в диапазоне дат (Топ-5 лиг)
INSERT INTO provider_endpoints (provider_id, endpoint, name, task_name, additional, update_frequency, cycle)
SELECT 2,
       'https://api.sportmonks.com/v3/football/fixtures/between/{start_date}/{end_date}',
       'fixturesSidelinedBetweenDate',
       'upsertFixturesSidelinedBetweenDate',
       '{"include": "sidelined.sideline", "filters": "fixtureLeagues:8,82,301,384,564"}'::jsonb,
       21600,
       'date'
WHERE NOT EXISTS (
    SELECT 1 FROM provider_endpoints WHERE provider_id = 2 AND task_name = 'upsertFixturesSidelinedBetweenDate'
);
