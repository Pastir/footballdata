package handler

import (
	"testing"

	"github.com/valyala/fastjson"
)

func TestParseTeamSidelinedPayload(t *testing.T) {
	raw := `{
		"data": {
			"id": 9,
			"sidelinedhistory": [
				{
					"id": 271144,
					"player_id": 982,
					"team_id": 9,
					"type_id": 1682,
					"season_id": null,
					"category": "doubtful",
					"start_date": "2023-05-28",
					"end_date": "2023-05-28",
					"games_missed": 1,
					"completed": true
				},
				{
					"id": 846929,
					"player_id": 11705403,
					"team_id": 9,
					"type_id": 536,
					"season_id": 25583,
					"category": "injury",
					"start_date": "2026-11-16",
					"end_date": null,
					"games_missed": 5,
					"completed": false
				}
			]
		}
	}`

	v, err := fastjson.Parse(raw)
	if err != nil {
		t.Fatalf("parse json: %v", err)
	}

	rows := parseTeamSidelinedPayload(v, "sidelinedhistory", "sidelined")
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rows))
	}
	if rows[0].ID != 271144 || rows[0].SeasonID != nil || !rows[0].Completed {
		t.Fatalf("unexpected row[0]: %+v", rows[0])
	}
	if rows[1].ID != 846929 || rows[1].SeasonID == nil || *rows[1].SeasonID != 25583 || rows[1].EndDate != nil || rows[1].Completed {
		t.Fatalf("unexpected row[1]: %+v", rows[1])
	}
}

func TestParseFixturesSidelinedPayload(t *testing.T) {
	raw := `{
		"data": [
			{
				"id": 19722051,
				"sidelined": [
					{
						"id": 10369220,
						"fixture_id": 19722051,
						"participant_id": 236,
						"player_id": 11705403,
						"sideline_id": 846929,
						"type_id": 536,
						"sideline": {
							"id": 846929,
							"player_id": 11705403,
							"team_id": 236,
							"type_id": 536,
							"season_id": null,
							"category": "injury",
							"start_date": "2026-11-16",
							"end_date": "2026-12-25",
							"games_missed": 5,
							"completed": false
						}
					}
				]
			}
		]
	}`

	v, err := fastjson.Parse(raw)
	if err != nil {
		t.Fatalf("parse json: %v", err)
	}

	sidelinedRows, fixtureRows := parseFixturesSidelinedPayload(v)
	if len(sidelinedRows) != 1 || len(fixtureRows) != 1 {
		t.Fatalf("expected 1 sidelined and 1 fixture link, got %d / %d", len(sidelinedRows), len(fixtureRows))
	}
	if fixtureRows[0].FixtureID != 19722051 || fixtureRows[0].SidelineID != 846929 {
		t.Fatalf("unexpected fixture link: %+v", fixtureRows[0])
	}
	if sidelinedRows[0].Category == nil || *sidelinedRows[0].Category != "injury" {
		t.Fatalf("unexpected sidelined row: %+v", sidelinedRows[0])
	}
}
