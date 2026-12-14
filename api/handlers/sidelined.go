package handler

import (
	"context"
	"fmt"
	"strings"

	"github.com/Pastir/footballdata/config"
	"github.com/Pastir/footballdata/db"
	"github.com/Pastir/footballdata/logs"
	"github.com/jackc/pgconn"
	"github.com/valyala/fastjson"
)

type sidelinedRow struct {
	ID          int
	PlayerID    int
	TeamID      int
	TypeID      *int
	SeasonID    *int
	Category    *string
	StartDate   *string
	EndDate     *string
	GamesMissed *int
	Completed   bool
}

type fixtureSidelinedRow struct {
	ID            int
	FixtureID     int
	ParticipantID int
	PlayerID      int
	SidelineID    int
	TypeID        *int
}

func optionalInt(v *fastjson.Value, key string) *int {
	if v == nil || !v.Exists(key) {
		return nil
	}
	field := v.Get(key)
	if field == nil || field.Type() == fastjson.TypeNull {
		return nil
	}
	val := field.GetInt()
	if val == 0 && field.Type() != fastjson.TypeNumber {
		return nil
	}
	return &val
}

func optionalString(v *fastjson.Value, key string) *string {
	if v == nil || !v.Exists(key) {
		return nil
	}
	field := v.Get(key)
	if field == nil || field.Type() == fastjson.TypeNull {
		return nil
	}
	s := strings.TrimSpace(string(field.GetStringBytes()))
	if s == "" {
		return nil
	}
	return &s
}

func parseSidelinedObject(v *fastjson.Value) (sidelinedRow, bool) {
	if v == nil || v.Type() != fastjson.TypeObject {
		return sidelinedRow{}, false
	}
	id := v.GetInt("id")
	playerID := v.GetInt("player_id")
	teamID := v.GetInt("team_id")
	if id == 0 || playerID == 0 || teamID == 0 {
		return sidelinedRow{}, false
	}

	return sidelinedRow{
		ID:          id,
		PlayerID:    playerID,
		TeamID:      teamID,
		TypeID:      optionalInt(v, "type_id"),
		SeasonID:    optionalInt(v, "season_id"),
		Category:    optionalString(v, "category"),
		StartDate:   optionalString(v, "start_date"),
		EndDate:     optionalString(v, "end_date"),
		GamesMissed: optionalInt(v, "games_missed"),
		Completed:   v.GetBool("completed"),
	}, true
}

func parseTeamSidelinedPayload(d *fastjson.Value, fields ...string) []sidelinedRow {
	if d == nil {
		return nil
	}
	data := d.Get("data")
	if data == nil {
		return nil
	}

	seen := make(map[int]bool)
	var rows []sidelinedRow

	collectFromTeamObj := func(obj *fastjson.Value) {
		if obj == nil || obj.Type() != fastjson.TypeObject {
			return
		}
		for _, field := range fields {
			arr := obj.GetArray(field)
			for _, item := range arr {
				if row, ok := parseSidelinedObject(item); ok && !seen[row.ID] {
					seen[row.ID] = true
					rows = append(rows, row)
				}
			}
		}
	}

	switch data.Type() {
	case fastjson.TypeObject:
		collectFromTeamObj(data)
	case fastjson.TypeArray:
		for _, obj := range data.GetArray() {
			collectFromTeamObj(obj)
		}
	}

	return rows
}

func parseFixturesSidelinedPayload(d *fastjson.Value) ([]sidelinedRow, []fixtureSidelinedRow) {
	if d == nil {
		return nil, nil
	}
	data := d.Get("data")
	if data == nil {
		return nil, nil
	}

	seenSidelined := make(map[int]bool)
	seenFixtureLink := make(map[int]bool)
	var sidelinedRows []sidelinedRow
	var fixtureRows []fixtureSidelinedRow

	collectFromFixtureObj := func(fix *fastjson.Value) {
		if fix == nil || fix.Type() != fastjson.TypeObject {
			return
		}
		fixtureID := fix.GetInt("id")
		for _, item := range fix.GetArray("sidelined") {
			if item == nil || item.Type() != fastjson.TypeObject {
				continue
			}

			linkID := item.GetInt("id")
			fID := item.GetInt("fixture_id")
			if fID == 0 {
				fID = fixtureID
			}
			partID := item.GetInt("participant_id")
			playerID := item.GetInt("player_id")
			sidelineID := item.GetInt("sideline_id")

			if linkID > 0 && fID > 0 && partID > 0 && playerID > 0 && sidelineID > 0 && !seenFixtureLink[linkID] {
				seenFixtureLink[linkID] = true
				fixtureRows = append(fixtureRows, fixtureSidelinedRow{
					ID:            linkID,
					FixtureID:     fID,
					ParticipantID: partID,
					PlayerID:      playerID,
					SidelineID:    sidelineID,
					TypeID:        optionalInt(item, "type_id"),
				})
			}

			if nested := item.Get("sideline"); nested != nil && nested.Type() == fastjson.TypeObject {
				if row, ok := parseSidelinedObject(nested); ok && !seenSidelined[row.ID] {
					seenSidelined[row.ID] = true
					sidelinedRows = append(sidelinedRows, row)
				}
			}
		}
	}

	switch data.Type() {
	case fastjson.TypeObject:
		collectFromFixtureObj(data)
	case fastjson.TypeArray:
		for _, fix := range data.GetArray() {
			collectFromFixtureObj(fix)
		}
	}

	return sidelinedRows, fixtureRows
}

// UpsertTeamSidelinedHistory сохраняет полную историю травм и дисквалификаций команды (teams/{teamID}?include=sidelinedHistory).
func UpsertTeamSidelinedHistory(d *fastjson.Value, taskData config.TaskData) {
	rows := parseTeamSidelinedPayload(d, "sidelinedhistory", "sidelined")
	if len(rows) == 0 {
		return
	}
	if err := execUpsertSidelined(context.Background(), rows); err != nil {
		logSidelinedError(taskData.Name(), "UpsertTeamSidelinedHistory", err)
	}
}

// UpsertTeamSidelined сохраняет текущий список травм и дисквалификаций команды (teams/{teamID}?include=sidelined).
func UpsertTeamSidelined(d *fastjson.Value, taskData config.TaskData) {
	rows := parseTeamSidelinedPayload(d, "sidelined")
	if len(rows) == 0 {
		return
	}
	if err := execUpsertSidelined(context.Background(), rows); err != nil {
		logSidelinedError(taskData.Name(), "UpsertTeamSidelined", err)
	}
}

// UpsertFixturesSidelinedBetweenDate сохраняет травмы и дисквалификации на матчи в диапазоне дат
// (fixtures/between/{start_date}/{end_date}?include=sidelined.sideline) в обе таблицы:
// provider_sidelined и provider_fixtures_sidelined.
func UpsertFixturesSidelinedBetweenDate(d *fastjson.Value, taskData config.TaskData) {
	sidelinedRows, fixtureRows := parseFixturesSidelinedPayload(d)
	ctx := context.Background()

	if len(sidelinedRows) > 0 {
		if err := execUpsertSidelined(ctx, sidelinedRows); err != nil {
			logSidelinedError(taskData.Name(), "UpsertFixturesSidelinedBetweenDate(sidelined)", err)
		}
	}
	if len(fixtureRows) > 0 {
		if err := execUpsertFixturesSidelined(ctx, fixtureRows); err != nil {
			logSidelinedError(taskData.Name(), "UpsertFixturesSidelinedBetweenDate(fixtures_sidelined)", err)
		}
	}
}

func execUpsertSidelined(ctx context.Context, rows []sidelinedRow) error {
	if db.DBx.PGxPool == nil || len(rows) == 0 {
		return nil
	}

	const batchSize = 500
	for start := 0; start < len(rows); start += batchSize {
		end := start + batchSize
		if end > len(rows) {
			end = len(rows)
		}
		batch := rows[start:end]

		var sb strings.Builder
		sb.WriteString(`INSERT INTO provider_sidelined (id, player_id, team_id, type_id, season_id, category, start_date, end_date, games_missed, completed) VALUES `)

		args := make([]interface{}, 0, len(batch)*10)
		for i, r := range batch {
			if i > 0 {
				sb.WriteString(",")
			}
			base := i*10 + 1
			sb.WriteString(fmt.Sprintf("($%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d)",
				base, base+1, base+2, base+3, base+4, base+5, base+6, base+7, base+8, base+9))
			args = append(args, r.ID, r.PlayerID, r.TeamID, r.TypeID, r.SeasonID, r.Category, r.StartDate, r.EndDate, r.GamesMissed, r.Completed)
		}

		sb.WriteString(` ON CONFLICT (id) DO UPDATE SET
			player_id    = EXCLUDED.player_id,
			team_id      = EXCLUDED.team_id,
			type_id      = COALESCE(EXCLUDED.type_id, provider_sidelined.type_id),
			season_id    = COALESCE(EXCLUDED.season_id, provider_sidelined.season_id),
			category     = COALESCE(EXCLUDED.category, provider_sidelined.category),
			start_date   = COALESCE(EXCLUDED.start_date, provider_sidelined.start_date),
			end_date     = COALESCE(EXCLUDED.end_date, provider_sidelined.end_date),
			games_missed = COALESCE(EXCLUDED.games_missed, provider_sidelined.games_missed),
			completed    = EXCLUDED.completed,
			updated_at   = NOW()`)

		if _, err := db.DBx.PGxPool.Exec(ctx, sb.String(), args...); err != nil {
			return err
		}
	}
	return nil
}

func execUpsertFixturesSidelined(ctx context.Context, rows []fixtureSidelinedRow) error {
	if db.DBx.PGxPool == nil || len(rows) == 0 {
		return nil
	}

	const batchSize = 500
	for start := 0; start < len(rows); start += batchSize {
		end := start + batchSize
		if end > len(rows) {
			end = len(rows)
		}
		batch := rows[start:end]

		var sb strings.Builder
		sb.WriteString(`INSERT INTO provider_fixtures_sidelined (id, fixture_id, participant_id, player_id, sideline_id, type_id) VALUES `)

		args := make([]interface{}, 0, len(batch)*6)
		for i, r := range batch {
			if i > 0 {
				sb.WriteString(",")
			}
			base := i*6 + 1
			sb.WriteString(fmt.Sprintf("($%d,$%d,$%d,$%d,$%d,$%d)",
				base, base+1, base+2, base+3, base+4, base+5))
			args = append(args, r.ID, r.FixtureID, r.ParticipantID, r.PlayerID, r.SidelineID, r.TypeID)
		}

		sb.WriteString(` ON CONFLICT (id) DO UPDATE SET
			fixture_id     = EXCLUDED.fixture_id,
			participant_id = EXCLUDED.participant_id,
			player_id      = EXCLUDED.player_id,
			sideline_id    = EXCLUDED.sideline_id,
			type_id        = COALESCE(EXCLUDED.type_id, provider_fixtures_sidelined.type_id),
			updated_at     = NOW()`)

		if _, err := db.DBx.PGxPool.Exec(ctx, sb.String(), args...); err != nil {
			return err
		}
	}
	return nil
}

func logSidelinedError(taskName, fnName string, err error) {
	if pgErr, ok := err.(*pgconn.PgError); ok {
		db.PGxConnError(taskName, fnName, pgErr)
		return
	}
	logs.ErrorLog(taskName, fnName, err)
}
