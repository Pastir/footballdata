package handler

import (
	"testing"

	"github.com/valyala/fastjson"
)

func TestParseSeasonStandingRows(t *testing.T) {
	rawJSON := `{
		"data": [
			{
				"id": 9001,
				"participant_id": 83,
				"sport_id": 1,
				"league_id": 564,
				"season_id": 27965,
				"stage_id": 77476900,
				"round_id": 408946,
				"position": 2,
				"result": "down",
				"points": 34,
				"standing_rule_id": 0,
				"details": [
					{"type_id": 129, "value": 14},
					{"type_id": 130, "value": 11},
					{"type_id": 131, "value": 1},
					{"type_id": 132, "value": 2},
					{"type_id": 133, "value": 40},
					{"type_id": 134, "value": 14}
				]
			},
			{
				"id": 9002,
				"participant_id": 83,
				"sport_id": 1,
				"league_id": 564,
				"season_id": 27965,
				"stage_id": 77476930,
				"round_id": 408942,
				"position": 1,
				"result": "up",
				"points": 0,
				"standing_rule_id": 0,
				"rule": {"id": 127567, "type_id": 180, "position": 1},
				"details": [
					{"type_id": 129, "value": 16},
					{"type_id": 130, "value": 12},
					{"type_id": 131, "value": 1},
					{"type_id": 132, "value": 3},
					{"type_id": 133, "value": 48},
					{"type_id": 134, "value": 17},
					{"type_id": 179, "value": 31},
					{"type_id": 187, "value": 37}
				]
			},
			{
				"id": 9003,
				"participant_id": 3468,
				"sport_id": 1,
				"league_id": 564,
				"season_id": 27965,
				"stage_id": 77476930,
				"position": 2,
				"result": "equal",
				"points": 36,
				"details": [
					{"type_id": 129, "value": 16},
					{"type_id": 130, "value": 11},
					{"type_id": 131, "value": 3},
					{"type_id": 132, "value": 2},
					{"type_id": 133, "value": 34},
					{"type_id": 134, "value": 13}
				]
			}
		]
	}`

	var p fastjson.Parser
	val, err := p.Parse(rawJSON)
	if err != nil {
		t.Fatalf("parse json: %v", err)
	}

	rows := parseSeasonStandingRows(val)
	if len(rows) != 2 {
		t.Fatalf("expected 2 deduplicated team rows, got %d", len(rows))
	}

	// Первая команда: должна остаться запись с более новой стадией 77476930, points=37 (из type_id=187), rule=127567
	barca := rows[0]
	if barca.participantID != 83 || barca.played != 16 || barca.points != 37 || barca.goalDifference != 31 {
		t.Errorf("unexpected barca row: %+v", barca)
	}
	if barca.standingRuleID == nil || *barca.standingRuleID != 127567 {
		t.Errorf("expected standingRuleID 127567 from nested rule, got %v", barca.standingRuleID)
	}

	// Вторая команда (live-формат без rule и без type_id=179): GD вычислен как 34-13=21, standingRuleID == nil (для сохранения COALESCE в БД)
	realRow := rows[1]
	if realRow.participantID != 3468 || realRow.goalDifference != 21 || realRow.points != 36 {
		t.Errorf("unexpected realRow: %+v", realRow)
	}
	if realRow.standingRuleID != nil {
		t.Errorf("expected nil standingRuleID when omitted in live payload, got %v", *realRow.standingRuleID)
	}
}
