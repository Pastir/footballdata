package publisher

import (
	"strings"
	"testing"
	"time"

	"github.com/Pastir/footballdata/analytics"
)

func TestBuildRescheduledFixturesRichPayload(t *testing.T) {
	kickoff := time.Date(2026, 12, 12, 19, 0, 0, 0, time.UTC)
	items := []analytics.RescheduledFixtureItem{
		{
			LeagueID:     564,
			RoundID:      408942,
			RoundName:    "19",
			FixtureStart: kickoff,
			TeamHomeID:   83,
			TeamHomeName: "Барселона",
			TeamAwayID:   7980,
			TeamAwayName: "Атлетико",
			OddsHome:     "1.52",
			OddsDraw:     "4.40",
			OddsAway:     "5.80",
			IsAdvanced:   true,
		},
		{
			LeagueID:     384,
			RoundID:      409100,
			RoundName:    "8",
			FixtureStart: kickoff.Add(45 * time.Minute),
			TeamHomeID:   43,
			TeamHomeName: "Лацио",
			TeamAwayID:   597,
			TeamAwayName: "Наполи",
			OddsHome:     "2.45",
			OddsDraw:     "3.20",
			OddsAway:     "2.95",
			IsAdvanced:   false,
		},
	}

	ranks := map[int]map[int64]int{
		564: {83: 1, 7980: 3},
		384: {43: 2, 597: 4},
	}

	payload := BuildRescheduledFixturesRichPayload(items, ranks)
	if len(payload.Blocks) != 2 {
		t.Fatalf("expected 2 blocks (heading + table), got %d", len(payload.Blocks))
	}
	if !strings.Contains(payload.Blocks[0].Text, "ВЫНЕСЕННЫЕ И ПЕРЕНЕСЁННЫЕ МАТЧИ ДНЯ") {
		t.Errorf("unexpected heading: %s", payload.Blocks[0].Text)
	}
	// Header + 2 league subheaders + 2 matches = 5 rows
	if len(payload.Blocks[1].Cells) != 5 {
		t.Fatalf("expected 5 table rows, got %d", len(payload.Blocks[1].Cells))
	}
	if payload.Blocks[1].Cells[2][1].Text != "Барселона (#1)" {
		t.Errorf("expected 'Барселона (#1)', got %q", payload.Blocks[1].Cells[2][1].Text)
	}
	if payload.Blocks[1].Cells[2][4].Text != "1.52 · 4.40 · 5.80" {
		t.Errorf("expected formatted odds, got %q", payload.Blocks[1].Cells[2][4].Text)
	}
}

func TestBuildLeadersEuroRichPayload(t *testing.T) {
	scorers := []EuroScorerItem{
		{PlayerName: "E. Haaland", TeamCode: "MCI", CountryFlag: "🏴󠁧󠁢󠁥󠁮󠁧󠁿", Goals: 16, Assists: 3},
		{PlayerName: "H. Kane", TeamCode: "FCB", CountryFlag: "🇩🇪", Goals: 15, Assists: 6},
		{PlayerName: "K. Mbappé", TeamCode: "RMA", CountryFlag: "🇪🇸", Goals: 14, Assists: 4},
		{PlayerName: "L. Martínez", TeamCode: "INT", CountryFlag: "🇮🇹", Goals: 12, Assists: 2},
	}

	payload := BuildLeadersEuroRichPayload(scorers)
	if len(payload.Blocks) != 3 {
		t.Fatalf("expected 3 blocks (2 headings + table), got %d", len(payload.Blocks))
	}
	if !strings.Contains(payload.Blocks[0].Text, "ЗОЛОТАЯ БУТСА") {
		t.Errorf("unexpected heading: %s", payload.Blocks[0].Text)
	}
	// Header + 4 players = 5 rows
	if len(payload.Blocks[2].Cells) != 5 {
		t.Fatalf("expected 5 rows, got %d", len(payload.Blocks[2].Cells))
	}
	if payload.Blocks[2].Cells[1][0].Text != "🥇" || payload.Blocks[2].Cells[1][3].Text != "16" {
		t.Errorf("unexpected top scorer row: %+v", payload.Blocks[2].Cells[1])
	}
	if payload.Blocks[2].Cells[4][0].Text != "4" {
		t.Errorf("expected rank '4' for 4th scorer, got %q", payload.Blocks[2].Cells[4][0].Text)
	}
}

func TestBuildFactRichPayload(t *testing.T) {
	rec := analytics.StreakRecord{
		LeagueID:       8,
		LeagueName:     "Premier League",
		EntityName:     "Астон Вилла",
		CoachName:      "Unai Emery",
		StreakType:     analytics.StreakTypeTeamUnbeaten,
		StreakTypeIcon: "🛡️",
		Scope:          analytics.StreakScopeLeague,
		ScopeName:      "В чемпионате",
		Length:         10,
		IsRecordLeague: true,
		FixturesHistory: []analytics.StreakMatchHistoryItem{
			{DateStr: "25.11", OpponentName: "Челси", TeamGoals: 2, OpponentGoals: 1, IsHome: true, Result: "W"},
			{DateStr: "02.12", OpponentName: "Арсенал", TeamGoals: 1, OpponentGoals: 1, IsHome: false, Result: "D"},
		},
		Metrics: map[string]interface{}{
			"goals_scored":   21,
			"goals_conceded": 7,
			"clean_sheets":   4,
		},
	}

	payload := BuildFactRichPayload(rec)
	if len(payload.Blocks) != 4 {
		t.Fatalf("expected 4 blocks (2 headings + matches table + stats table), got %d", len(payload.Blocks))
	}
	if !strings.Contains(payload.Blocks[0].Text, "АСТОН ВИЛЛА: 10 МАТЧЕЙ БЕЗ ПОРАЖЕНИЙ") {
		t.Errorf("unexpected heading: %s", payload.Blocks[0].Text)
	}
	// Match table: header + 2 matches = 3 rows
	if len(payload.Blocks[2].Cells) != 3 {
		t.Fatalf("expected 3 rows in match table, got %d", len(payload.Blocks[2].Cells))
	}
	if payload.Blocks[2].Cells[1][1].Text != "Челси (Д)" || payload.Blocks[2].Cells[1][2].Text != "2:1" {
		t.Errorf("unexpected match row: %+v", payload.Blocks[2].Cells[1])
	}
	// Stats table must include league best status
	if !strings.Contains(payload.Blocks[3].Cells[0][1].Text, "ЛУЧШАЯ СЕРИЯ СЕЗОНА") {
		t.Errorf("expected league best badge in stats table, got %q", payload.Blocks[3].Cells[0][1].Text)
	}
}
