package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/Pastir/footballdata/config"
	"github.com/Pastir/footballdata/db"
	"github.com/Pastir/footballdata/logs"
	"github.com/davecgh/go-spew/spew"
	"github.com/jackc/pgx/v4"
	"github.com/valyala/fastjson"
)

// UpsertStandings - standings processing
func UpsertStandings(d *fastjson.Value, taskData config.TaskData) {

	data := d.GetArray("data")

	query := `INSERT INTO provider_standings(id, participant_id, sport_id, league_id, season_id, stage_id, group_id, 
                               round_id, position, result, points, standing_rule_id) VALUES `
	conflictQuery := ` ON CONFLICT (participant_id, season_id, round_id) DO UPDATE SET id = EXCLUDED.id
                                                      ,sport_id         = EXCLUDED.sport_id
                                                      ,league_id        = EXCLUDED.league_id
                                                      ,stage_id         = EXCLUDED.stage_id
                                                      ,group_id         = EXCLUDED.group_id
                                                      ,position         = EXCLUDED.position
                                                      ,result           = EXCLUDED.result
                                                      ,points           = EXCLUDED.points
                                                      ,standing_rule_id = EXCLUDED.standing_rule_id
                                                      ,updated_at   = NOW()`

	var qi string
	for _, v := range data {
		qi += fmt.Sprintf("(%s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s),", db.CastInterfaceString(v.GetInt("id")),
			db.CastInterfaceString(v.GetInt("participant_id")),
			db.CastInterfaceString(v.GetInt("sport_id")),
			db.CastInterfaceString(v.GetInt("league_id")),
			db.CastInterfaceString(v.GetInt("season_id")),
			db.CastInterfaceString(v.GetInt("stage_id")),
			db.CastInterfaceString(v.GetInt("group_id")),
			db.CastInterfaceString(v.GetInt("round_id")),
			db.CastInterfaceString(v.GetInt("position")),
			db.CastInterfaceString(string(v.GetStringBytes("result"))),
			db.CastInterfaceString(v.GetInt("points")),
			db.CastInterfaceString(v.GetInt("standing_rule_id")),
		)
	}

	if strings.Compare(qi, "") != 0 {
		q := query + strings.TrimRight(qi, ",") + conflictQuery
		_, err := db.DBx.PGxPool.Exec(context.Background(), q)
		if err != nil {
			spew.Dump(err)
			logs.ErrorLog("upsertStandings", "UpsertStandings", err)
		}
	}

	UpsertStandingsDetails(d)
	UpsertGroup(d)
	UpsertStandingsPositionRules(d)
}

// UpsertStandingsSeasons сохраняет актуальную таблицу сезона из /v3/football/standings/seasons/{seasonID}
// в витрину provider_season_standings без затрагивания потурового архива provider_standings.
func UpsertStandingsSeasons(d *fastjson.Value, taskData config.TaskData) {
	upsertSeasonStandingsSource(d, "season", "upsertStandingsSeasons")
}

// UpsertStandingsLive обновляет живую таблицу из /v3/football/standings/live/leagues/{leagueID}
// напрямую в витрине provider_season_standings (ключ season_id + participant_id),
// сохраняя потуровый архив provider_standings нетронутым.
func UpsertStandingsLive(d *fastjson.Value, taskData config.TaskData) {
	upsertSeasonStandingsSource(d, "live", "upsertStandingsLive")
}

type seasonStandingRow struct {
	seasonID       int
	participantID  int
	providerID     int64
	sportID        int
	leagueID       int
	stageID        int64
	groupID        *int
	roundID        *int
	position       int
	result         string
	points         int
	played         int
	wins           int
	draws          int
	lost           int
	scored         int
	conceded       int
	goalDifference int
	standingRuleID *int
	detailsJSON    []byte
}

func parseSeasonStandingRows(d *fastjson.Value) []seasonStandingRow {
	if d == nil {
		return nil
	}
	data := d.GetArray("data")
	if len(data) == 0 {
		return nil
	}

	byKey := make(map[[2]int]seasonStandingRow, len(data))
	var keysOrder [][2]int

	for _, v := range data {
		seasonID := v.GetInt("season_id")
		participantID := v.GetInt("participant_id")
		leagueID := v.GetInt("league_id")
		if seasonID <= 0 || participantID <= 0 || leagueID <= 0 {
			continue
		}

		stageID := v.GetInt64("stage_id")
		key := [2]int{seasonID, participantID}
		if prev, exists := byKey[key]; exists {
			// Если в сезоне несколько стадий, оставляем более актуальную (с большим stage_id)
			if stageID < prev.stageID {
				continue
			}
		} else {
			keysOrder = append(keysOrder, key)
		}

		var (
			played, wins, draws, lost    int
			scored, conceded, gd, totPts int
			hasGD, hasTotPts             bool
			detailsMap                   = make(map[string]int)
		)

		for _, det := range v.GetArray("details") {
			typeID := det.GetInt("type_id")
			if typeID <= 0 {
				continue
			}
			val := det.GetInt("value")
			detailsMap[strconv.Itoa(typeID)] = val
			switch typeID {
			case 129:
				played = val
			case 130:
				wins = val
			case 131:
				draws = val
			case 132:
				lost = val
			case 133:
				scored = val
			case 134:
				conceded = val
			case 179:
				gd = val
				hasGD = true
			case 187:
				totPts = val
				hasTotPts = true
			}
		}

		points := v.GetInt("points")
		if points == 0 && hasTotPts {
			points = totPts
		}
		if !hasGD {
			gd = scored - conceded
		}

		var groupIDPtr *int
		if g := v.GetInt("group_id"); g > 0 {
			groupIDPtr = &g
		}
		var roundIDPtr *int
		if r := v.GetInt("round_id"); r > 0 {
			roundIDPtr = &r
		}

		ruleID := v.GetInt("standing_rule_id")
		if ruleID <= 0 {
			if ruleObj := v.Get("rule"); ruleObj != nil {
				ruleID = ruleObj.GetInt("id")
			}
		}
		var ruleIDPtr *int
		if ruleID > 0 {
			ruleIDPtr = &ruleID
		}

		detailsBytes, _ := json.Marshal(detailsMap)
		if len(detailsBytes) == 0 {
			detailsBytes = []byte("{}")
		}

		byKey[key] = seasonStandingRow{
			seasonID:       seasonID,
			participantID:  participantID,
			providerID:     v.GetInt64("id"),
			sportID:        v.GetInt("sport_id"),
			leagueID:       leagueID,
			stageID:        stageID,
			groupID:        groupIDPtr,
			roundID:        roundIDPtr,
			position:       v.GetInt("position"),
			result:         string(v.GetStringBytes("result")),
			points:         points,
			played:         played,
			wins:           wins,
			draws:          draws,
			lost:           lost,
			scored:         scored,
			conceded:       conceded,
			goalDifference: gd,
			standingRuleID: ruleIDPtr,
			detailsJSON:    detailsBytes,
		}
	}

	rows := make([]seasonStandingRow, 0, len(keysOrder))
	for _, key := range keysOrder {
		rows = append(rows, byKey[key])
	}
	return rows
}

func upsertSeasonStandingsSource(d *fastjson.Value, source, taskLogName string) {
	rows := parseSeasonStandingRows(d)
	if len(rows) == 0 {
		return
	}

	const upsertSQL = `
		INSERT INTO provider_season_standings (
			season_id, participant_id, provider_id, sport_id, league_id,
			stage_id, group_id, round_id, position, result,
			points, played, wins, draws, lost,
			scored, conceded, goal_difference, standing_rule_id,
			source, details, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5,
			$6, $7, $8, $9, $10,
			$11, $12, $13, $14, $15,
			$16, $17, $18, $19,
			$20, $21, NOW(), NOW()
		)
		ON CONFLICT (season_id, participant_id) DO UPDATE SET
			provider_id      = CASE WHEN EXCLUDED.provider_id > 0 THEN EXCLUDED.provider_id ELSE provider_season_standings.provider_id END,
			sport_id         = COALESCE(NULLIF(EXCLUDED.sport_id, 0), provider_season_standings.sport_id),
			league_id        = EXCLUDED.league_id,
			stage_id         = CASE WHEN EXCLUDED.stage_id > 0 THEN EXCLUDED.stage_id ELSE provider_season_standings.stage_id END,
			group_id         = COALESCE(EXCLUDED.group_id, provider_season_standings.group_id),
			round_id         = COALESCE(EXCLUDED.round_id, provider_season_standings.round_id),
			position         = EXCLUDED.position,
			result           = EXCLUDED.result,
			points           = EXCLUDED.points,
			played           = EXCLUDED.played,
			wins             = EXCLUDED.wins,
			draws            = EXCLUDED.draws,
			lost             = EXCLUDED.lost,
			scored           = EXCLUDED.scored,
			conceded         = EXCLUDED.conceded,
			goal_difference  = EXCLUDED.goal_difference,
			standing_rule_id = COALESCE(EXCLUDED.standing_rule_id, provider_season_standings.standing_rule_id),
			source           = EXCLUDED.source,
			details          = EXCLUDED.details,
			updated_at       = NOW()
	`

	batch := &pgx.Batch{}
	for _, r := range rows {
		batch.Queue(upsertSQL,
			r.seasonID, r.participantID, r.providerID, r.sportID, r.leagueID,
			r.stageID, r.groupID, r.roundID, r.position, r.result,
			r.points, r.played, r.wins, r.draws, r.lost,
			r.scored, r.conceded, r.goalDifference, r.standingRuleID,
			source, r.detailsJSON,
		)
	}

	br := db.DBx.PGxPool.SendBatch(context.Background(), batch)
	for range rows {
		if _, err := br.Exec(); err != nil {
			logs.ErrorLog(taskLogName, "upsertSeasonStandingsSource", err)
		}
	}
	_ = br.Close()

	UpsertGroup(d)
	UpsertStandingsPositionRules(d)
}

// UpsertStandingsPositionRules upsert standings position rules
func UpsertStandingsPositionRules(d *fastjson.Value) {
	data := d.GetArray("data")

	query := `INSERT INTO provider_standings_position_rules(id, model_type, model_id, type_id, position) VALUES `
	conflictQuery := ` ON CONFLICT (id) DO UPDATE SET model_type = EXCLUDED.model_type
                                                      ,model_id= EXCLUDED.model_id
                                                      ,type_id = EXCLUDED.type_id
                                                      ,position = EXCLUDED.position
                                                      ,updated_at = NOW()`

	rulesByID := make(map[int]string)
	for _, form := range data {
		v := form.Get("rule")
		if v != nil && v.GetInt("id") != 0 {
			rulesByID[v.GetInt("id")] = fmt.Sprintf("(%s, %s, %s, %s, %s),",
				db.CastInterfaceString(v.GetInt("id")),
				db.CastInterfaceString(string(v.GetStringBytes("model_type"))),
				db.CastInterfaceString(v.GetInt("model_id")),
				db.CastInterfaceString(v.GetInt("type_id")),
				db.CastInterfaceString(v.GetInt("position")))
		}
	}

	var qi string
	for _, row := range rulesByID {
		qi += row
	}

	if strings.Compare(qi, "") != 0 {
		q := query + strings.TrimRight(qi, ",") + conflictQuery
		_, err := db.DBx.PGxPool.Exec(context.Background(), q)
		if err != nil {
			logs.ErrorLog("upsertStandings", "UpsertStandingsPositionRules", err)
		}
	}

}

// UpsertStandingsDetails - upsert standings details processing
func UpsertStandingsDetails(d *fastjson.Value) {

	data := d.GetArray("data")

	var standingIds []string
	for _, tm := range data {
		if sId := tm.GetInt("id"); sId > 0 {
			standingIds = append(standingIds, strconv.Itoa(sId))
		}
	}
	if len(standingIds) > 0 {
		delQuery := fmt.Sprintf("DELETE FROM provider_standings_details WHERE standing_id IN (%s)", strings.Join(standingIds, ","))
		_, _ = db.DBx.PGxPool.Exec(context.Background(), delQuery)
	}

	query := `INSERT INTO provider_standings_details(id, standing_id, type_id, standing_type, value) VALUES `
	conflictQuery := ` ON CONFLICT (id) DO UPDATE SET standing_id = EXCLUDED.standing_id
                                                      ,type_id    = EXCLUDED.type_id
                                                      ,value      = EXCLUDED.value
                                                      ,standing_type = EXCLUDED.standing_type
                                                      ,updated_at = NOW()`
	var qi string
	for _, tm := range data {
		standingId := tm.GetInt("id")
		detailsArr := tm.GetArray("details")
		for _, v := range detailsArr {
			sId := v.GetInt("standing_id")
			if sId == 0 {
				sId = standingId
			}
			qi += fmt.Sprintf("(%s, %s, %s, %s, %s),",
				db.CastInterfaceString(v.GetInt("id")),
				db.CastInterfaceString(sId),
				db.CastInterfaceString(v.GetInt("type_id")),
				db.CastInterfaceString(string(v.GetStringBytes("standing_type"))),
				db.CastInterfaceString(v.GetInt("value")),
			)
		}
	}

	if strings.Compare(qi, "") != 0 {
		q := query + strings.TrimRight(qi, ",") + conflictQuery
		_, err := db.DBx.PGxPool.Exec(context.Background(), q)
		if err != nil {
			logs.ErrorLog("upsertStandings", "UpsertStandingsDetails", err)
		}
	}
}

// UpsertGroup - upsert standings processing
func UpsertGroup(d *fastjson.Value) {

	data := d.GetArray("data")

	query := `INSERT INTO provider_groups(id, sport_id, league_id, season_id, stage_id, name, starting_at, ending_at) VALUES `
	conflictQuery := ` ON CONFLICT (id) DO UPDATE SET sport_id     = EXCLUDED.sport_id
                                                      ,league_id   = EXCLUDED.league_id
                                                      ,season_id   = EXCLUDED.season_id
                                                      ,stage_id    = EXCLUDED.stage_id
                                                      ,name        = EXCLUDED.name
                                                      ,starting_at = EXCLUDED.starting_at
                                                      ,ending_at   = EXCLUDED.ending_at
                                                      ,updated_at  = NOW()`

	var qi string
	groupId := make(map[int]string)

	for _, st := range data {
		v := st.Get("group")

		if v != nil && v.GetInt("id") > 0 {
			groupId[v.GetInt("id")] = fmt.Sprintf("(%s, %s, %s, %s, %s, %s, %s, %s),",
				db.CastInterfaceString(v.GetInt("id")),
				db.CastInterfaceString(v.GetInt("sport_id")),
				db.CastInterfaceString(v.GetInt("league_id")),
				db.CastInterfaceString(v.GetInt("season_id")),
				db.CastInterfaceString(v.GetInt("stage_id")),
				db.CastInterfaceString(string(v.GetStringBytes("name"))),
				db.CastInterfaceString(string(v.GetStringBytes("starting_at"))),
				db.CastInterfaceString(string(v.GetStringBytes("ending_at"))),
			)
		}
	}

	if len(groupId) > 0 {
		for _, v := range groupId {
			qi += v
		}

		q := query + strings.TrimRight(qi, ",") + conflictQuery
		_, err := db.DBx.PGxPool.Exec(context.Background(), q)
		if err != nil {
			logs.ErrorLog("upsertStandings", "UpsertGroup", err)
		}
	}
}

