package analytics

import (
	"strings"
	"testing"
)

func TestDetectLateDrama_Comeback(t *testing.T) {
	// Ipswich 2:1 Fulham
	// Iwobi 42' (0:1)
	// Ouattara 88' (1:1)
	// O'Shea 90+1' (2:1)
	hScore := 2
	aScore := 1
	extraMin := 1
	st := "FT"

	m := RoundResultMatch{
		FixtureID:    19722147,
		TeamHomeID:   1,
		TeamHomeName: "Ипсвич",
		TeamAwayID:   2,
		TeamAwayName: "Фулхэм",
		StateShort:   &st,
		Scores: MatchScores{
			HomeCurrent: &hScore,
			AwayCurrent: &aScore,
		},
		Events: []MatchEvent{
			{Minute: 42, TeamID: 2, Type: "goal", Result: "0-1", Player: "Iwobi"},
			{Minute: 88, TeamID: 1, Type: "goal", Result: "1-1", Player: "Ouattara"},
			{Minute: 90, ExtraMinute: &extraMin, TeamID: 1, Type: "goal", Result: "2-1", Player: "O'Shea"},
		},
	}

	info := LeagueSeasonInfo{LeagueID: 8, LeagueName: "Премьер-лига"}

	anomaly, ok := detectLateDrama(m, info)
	if !ok {
		t.Fatalf("expected comeback to be detected, got ok=false")
	}

	if anomaly.BadgeText != "Камбэк тура" {
		t.Errorf("expected BadgeText 'Камбэк тура', got '%s'", anomaly.BadgeText)
	}

	if anomaly.SeverityScore < 95.0 {
		t.Errorf("expected high severity for comeback, got %.1f", anomaly.SeverityScore)
	}

	if !strings.Contains(anomaly.FooterQuote, "2 гола за 3 минуты") {
		t.Errorf("expected quote to mention '2 гола за 3 минуты', got: %s", anomaly.FooterQuote)
	}

	if !strings.Contains(anomaly.TagText, "Камбэк за 3 минуты") {
		t.Errorf("expected tag to mention 'Камбэк за 3 минуты', got: %s", anomaly.TagText)
	}
}

func TestDetectLateDrama_TwoStoppageTimeGoals(t *testing.T) {
	// Сценарий: 1:1 до добавленного времени, затем на 90+2' и 90+5' забиты два мяча
	hScore := 3
	aScore := 1
	extra2 := 2
	extra5 := 5
	st := "FT"

	m := RoundResultMatch{
		FixtureID:    19722999,
		TeamHomeID:   1,
		TeamHomeName: "Астон Вилла",
		TeamAwayID:   2,
		TeamAwayName: "Борнмут",
		StateShort:   &st,
		Scores: MatchScores{
			HomeCurrent: &hScore,
			AwayCurrent: &aScore,
		},
		Events: []MatchEvent{
			{Minute: 30, TeamID: 1, Type: "goal", Result: "1-0", Player: "Watkins"},
			{Minute: 60, TeamID: 2, Type: "goal", Result: "1-1", Player: "Solanke"},
			{Minute: 90, ExtraMinute: &extra2, TeamID: 1, Type: "goal", Result: "2-1", Player: "Rogers"},
			{Minute: 90, ExtraMinute: &extra5, TeamID: 1, Type: "goal", Result: "3-1", Player: "Duran"},
		},
	}

	info := LeagueSeasonInfo{LeagueID: 8, LeagueName: "Премьер-лига"}
	anomaly, ok := detectLateDrama(m, info)
	if !ok {
		t.Fatalf("expected late drama for 90+2' and 90+5' goals")
	}
	if !strings.Contains(anomaly.FooterQuote, "90+2' и 90+5'") {
		t.Errorf("expected both 90+2' and 90+5' in quote, got: %s", anomaly.FooterQuote)
	}
}

func TestDetectGoalkeeperWall_LosingKeeperIgnored(t *testing.T) {
	// Наполи 1:0 Торино — у вратаря Торино 9 сейвов, но команда проиграла -> НЕ должен выделяться!
	hScore := 1
	aScore := 0
	st := "FT"
	hSaves := 2.0
	aSaves := 9.0

	m := RoundResultMatch{
		FixtureID:    19723001,
		TeamHomeID:   10,
		TeamHomeName: "Наполи",
		TeamAwayID:   20,
		TeamAwayName: "Торино",
		StateShort:   &st,
		Scores: MatchScores{
			HomeCurrent: &hScore,
			AwayCurrent: &aScore,
		},
		Stats: map[string]MatchStatMetric{
			"saves": {Code: "saves", Home: &hSaves, Away: &aSaves},
		},
	}

	info := LeagueSeasonInfo{LeagueID: 384, LeagueName: "Серия А"}
	if _, ok := detectGoalkeeperWall(m, info); ok {
		t.Errorf("expected losing goalkeeper with 9 saves NOT to be selected as GoalkeeperWall")
	}

	// А если Торино удержал ничью 0:0 с 9 сейвами — должен выделяться!
	hScoreDraw := 0
	m.Scores.HomeCurrent = &hScoreDraw
	if anomaly, ok := detectGoalkeeperWall(m, info); !ok {
		t.Errorf("expected drawing goalkeeper with 9 saves to be selected")
	} else if !strings.Contains(anomaly.FooterQuote, "спасли ничью") {
		t.Errorf("expected 'спасли ничью' in quote, got: %s", anomaly.FooterQuote)
	}
}

func TestDetectBlowoutAndGoalFest(t *testing.T) {
	st := "FT"
	info := LeagueSeasonInfo{LeagueID: 8, LeagueName: "Премьер-лига"}

	// 1. Разгром 7:1 (разница 6 мячей)
	h7, a1 := 7, 1
	mBlowout := RoundResultMatch{
		FixtureID:    19723002,
		TeamHomeName: "Бавария",
		TeamAwayName: "Бохум",
		StateShort:   &st,
		Scores:       MatchScores{HomeCurrent: &h7, AwayCurrent: &a1},
	}
	if a, ok := detectBlowout(mBlowout, info); !ok || a.Type != AnomalyTypeBlowout {
		t.Errorf("expected blowout 7:1 to be detected")
	}

	// 2. Открытый футбол 4:4 (8 голов на двоих)
	h4, a4 := 4, 4
	mFest := RoundResultMatch{
		FixtureID:    19723003,
		TeamHomeName: "Челси",
		TeamAwayName: "Манчестер Сити",
		StateShort:   &st,
		Scores:       MatchScores{HomeCurrent: &h4, AwayCurrent: &a4},
	}
	if a, ok := detectGoalFest(mFest, info); !ok || a.Type != AnomalyTypeGoalFest {
		t.Errorf("expected goal fest 4:4 to be detected")
	}
}

func TestDetectLateDrama_ConsolationGoalIgnored(t *testing.T) {
	// Chelsea 4:3 Brighton
	// Chelsea led 4:2, Brighton scored at 90+6' (4:3) - should NOT trigger late drama
	hScore := 4
	aScore := 3
	extraMin := 6
	st := "FT"

	m := RoundResultMatch{
		FixtureID:    19722191,
		TeamHomeID:   10,
		TeamHomeName: "Челси",
		TeamAwayID:   20,
		TeamAwayName: "Брайтон",
		StateShort:   &st,
		Scores: MatchScores{
			HomeCurrent: &hScore,
			AwayCurrent: &aScore,
		},
		Events: []MatchEvent{
			{Minute: 15, TeamID: 10, Type: "goal", Result: "1-0", Player: "Palmer"},
			{Minute: 28, TeamID: 10, Type: "goal", Result: "2-0", Player: "Palmer"},
			{Minute: 31, TeamID: 20, Type: "goal", Result: "2-1", Player: "Rutter"},
			{Minute: 41, TeamID: 10, Type: "goal", Result: "3-1", Player: "Palmer"},
			{Minute: 65, TeamID: 10, Type: "goal", Result: "4-1", Player: "Palmer"},
			{Minute: 70, TeamID: 20, Type: "goal", Result: "4-2", Player: "Baleba"},
			{Minute: 90, ExtraMinute: &extraMin, TeamID: 20, Type: "goal", Result: "4-3", Player: "Ferguson"},
		},
	}

	info := LeagueSeasonInfo{LeagueID: 8, LeagueName: "Премьер-лига"}

	_, ok := detectLateDrama(m, info)
	if ok {
		t.Errorf("expected consolation goal at 90+6' to be ignored, but detectLateDrama returned true")
	}
}

func TestDetectLateDrama_LateEqualizer(t *testing.T) {
	// Bournemouth 1:1 Everton (Everton equalized at 90+1')
	hScore := 1
	aScore := 1
	extraMin := 1
	st := "FT"

	m := RoundResultMatch{
		FixtureID:    19722193,
		TeamHomeID:   30,
		TeamHomeName: "Борнмут",
		TeamAwayID:   40,
		TeamAwayName: "Эвертон",
		StateShort:   &st,
		Scores: MatchScores{
			HomeCurrent: &hScore,
			AwayCurrent: &aScore,
		},
		Events: []MatchEvent{
			{Minute: 50, TeamID: 30, Type: "goal", Result: "1-0", Player: "Semenyo"},
			{Minute: 90, ExtraMinute: &extraMin, TeamID: 40, Type: "goal", Result: "1-1", Player: "Beto"},
		},
	}

	info := LeagueSeasonInfo{LeagueID: 8, LeagueName: "Премьер-лига"}

	anomaly, ok := detectLateDrama(m, info)
	if !ok {
		t.Fatalf("expected late equalizer to be detected, got false")
	}

	if anomaly.BadgeText != "Спасение 90+" {
		t.Errorf("expected BadgeText 'Спасение 90+', got '%s'", anomaly.BadgeText)
	}
}

func TestPluralHelpers(t *testing.T) {
	if pluralMinutes(1) != "1 минуту" {
		t.Errorf("expected '1 минуту', got '%s'", pluralMinutes(1))
	}
	if pluralMinutes(2) != "2 минуты" {
		t.Errorf("expected '2 минуты', got '%s'", pluralMinutes(2))
	}
	if pluralMinutes(3) != "3 минуты" {
		t.Errorf("expected '3 минуты', got '%s'", pluralMinutes(3))
	}
	if pluralMinutes(5) != "5 минут" {
		t.Errorf("expected '5 минут', got '%s'", pluralMinutes(5))
	}

	if pluralGoals(1) != "1 гол" {
		t.Errorf("expected '1 гол', got '%s'", pluralGoals(1))
	}
	if pluralGoals(2) != "2 гола" {
		t.Errorf("expected '2 гола', got '%s'", pluralGoals(2))
	}
	if pluralGoals(5) != "5 голов" {
		t.Errorf("expected '5 голов', got '%s'", pluralGoals(5))
	}
}
