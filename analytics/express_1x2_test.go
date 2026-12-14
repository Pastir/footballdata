package analytics

import (
	"testing"
	"time"
)

func makeHist(id, homeID, awayID, hg, ag int, hShots, aShots, hSOT, aSOT, hCorn, aCorn, hPoss, aPoss float64) HistoricalMatchStat {
	return HistoricalMatchStat{
		FixtureID:   id,
		StartingAt:  time.Now().AddDate(0, 0, -id),
		HomeTeamID:  homeID,
		AwayTeamID:  awayID,
		HomeGoals:   hg,
		AwayGoals:   ag,
		HomeShots:   hShots,
		AwayShots:   aShots,
		HomeSOT:     hSOT,
		AwaySOT:     aSOT,
		HomeCorners: hCorn,
		AwayCorners: aCorn,
		HomePoss:    hPoss,
		AwayPoss:    aPoss,
		HasStats:    true,
	}
}

func TestEvaluate1X2Candidates_HomeAndAwayFavoritesAndVeto(t *testing.T) {
	cfg := DefaultExpress1X2Config()

	// 1. Сильный домашний фаворит (Ювентус #3 vs Монца #16, кэф 1.38)
	juvMonza := Match1X2Context{
		Match: ExpressCandidateMatch{
			FixtureID: 101, LeagueID: 384, HomeTeamID: 625, AwayTeamID: 1628,
			HomeTeamRu: "Ювентус", AwayTeamRu: "Монца",
			OddsHome: 1.38, OddsDraw: 4.80, OddsAway: 7.50,
			HomeFormRank: 3, AwayFormRank: 16,
			StartingAt: time.Now().Add(24 * time.Hour),
		},
		VenueH2H: []HistoricalMatchStat{
			makeHist(1, 625, 1628, 2, 0, 17, 6, 7, 2, 8, 2, 62, 38),
			makeHist(2, 625, 1628, 3, 1, 19, 7, 8, 2, 7, 3, 60, 40),
			makeHist(3, 625, 1628, 2, 0, 15, 5, 6, 1, 6, 2, 59, 41),
		},
		AllH2H: []HistoricalMatchStat{
			makeHist(1, 625, 1628, 2, 0, 17, 6, 7, 2, 8, 2, 62, 38),
			makeHist(2, 1628, 625, 0, 2, 7, 16, 2, 6, 3, 7, 41, 59),
			makeHist(3, 625, 1628, 3, 1, 19, 7, 8, 2, 7, 3, 60, 40),
		},
		HomeLast5Home: []HistoricalMatchStat{
			makeHist(10, 625, 999, 2, 0, 18, 6, 7, 2, 7, 2, 61, 39),
			makeHist(11, 625, 998, 3, 0, 20, 5, 8, 1, 8, 2, 64, 36),
			makeHist(12, 625, 997, 2, 1, 16, 8, 6, 3, 6, 3, 58, 42),
			makeHist(13, 625, 996, 1, 0, 15, 7, 5, 2, 6, 3, 57, 43),
			makeHist(14, 625, 995, 2, 0, 17, 6, 7, 2, 7, 2, 60, 40),
		},
		AwayLast5Away: []HistoricalMatchStat{
			makeHist(20, 888, 1628, 2, 0, 16, 6, 6, 2, 7, 2, 60, 40),
			makeHist(21, 887, 1628, 3, 1, 18, 7, 7, 2, 8, 3, 62, 38),
			makeHist(22, 886, 1628, 1, 0, 14, 6, 5, 2, 6, 2, 57, 43),
			makeHist(23, 885, 1628, 2, 0, 15, 5, 6, 1, 7, 2, 59, 41),
			makeHist(24, 884, 1628, 1, 1, 13, 8, 4, 3, 5, 3, 55, 45),
		},
		HomeLast5All: []HistoricalMatchStat{
			makeHist(10, 625, 999, 2, 0, 18, 6, 7, 2, 7, 2, 61, 39),
			makeHist(15, 994, 625, 0, 2, 8, 15, 2, 6, 3, 6, 42, 58),
			makeHist(11, 625, 998, 3, 0, 20, 5, 8, 1, 8, 2, 64, 36),
			makeHist(16, 993, 625, 1, 1, 10, 12, 3, 4, 4, 5, 48, 52),
			makeHist(12, 625, 997, 2, 1, 16, 8, 6, 3, 6, 3, 58, 42),
		},
		AwayLast5All: []HistoricalMatchStat{
			makeHist(20, 888, 1628, 2, 0, 16, 6, 6, 2, 7, 2, 60, 40),
			makeHist(25, 1628, 883, 0, 1, 8, 13, 2, 5, 3, 6, 45, 55),
			makeHist(21, 887, 1628, 3, 1, 18, 7, 7, 2, 8, 3, 62, 38),
			makeHist(26, 1628, 882, 1, 2, 9, 14, 3, 5, 4, 6, 46, 54),
			makeHist(22, 886, 1628, 1, 0, 14, 6, 5, 2, 6, 2, 57, 43),
		},
	}

	// 2. Сильный выездной фаворит (П2) БЕЗ очных встреч (Вариант А — перераспределение веса H2H!)
	awayFavNoH2H := Match1X2Context{
		Match: ExpressCandidateMatch{
			FixtureID: 102, LeagueID: 384, HomeTeamID: 268, AwayTeamID: 2930,
			HomeTeamRu: "Комо", AwayTeamRu: "Интер",
			OddsHome: 6.80, OddsDraw: 4.50, OddsAway: 1.45,
			HomeFormRank: 17, AwayFormRank: 1,
			StartingAt: time.Now().Add(26 * time.Hour),
		},
		// VenueH2H и AllH2H пустые (новичок лиги)
		HomeLast5Home: []HistoricalMatchStat{
			makeHist(30, 268, 701, 0, 2, 7, 16, 2, 6, 3, 7, 40, 60),
			makeHist(31, 268, 702, 1, 3, 8, 17, 2, 7, 3, 8, 42, 58),
			makeHist(32, 268, 703, 0, 1, 9, 14, 2, 5, 4, 6, 44, 56),
			makeHist(33, 268, 704, 1, 1, 10, 13, 3, 4, 4, 5, 46, 54),
			makeHist(34, 268, 705, 0, 2, 6, 15, 1, 6, 2, 7, 39, 61),
		},
		AwayLast5Away: []HistoricalMatchStat{
			makeHist(40, 711, 2930, 0, 3, 6, 18, 2, 8, 2, 8, 38, 62),
			makeHist(41, 712, 2930, 1, 2, 8, 16, 3, 6, 3, 7, 41, 59),
			makeHist(42, 713, 2930, 0, 2, 7, 17, 2, 7, 3, 7, 40, 60),
			makeHist(43, 714, 2930, 0, 1, 9, 15, 2, 5, 4, 6, 43, 57),
			makeHist(44, 715, 2930, 1, 3, 7, 19, 2, 8, 3, 8, 39, 61),
		},
		HomeLast5All: []HistoricalMatchStat{
			makeHist(30, 268, 701, 0, 2, 7, 16, 2, 6, 3, 7, 40, 60),
			makeHist(35, 706, 268, 2, 0, 15, 6, 6, 2, 7, 2, 60, 40),
			makeHist(31, 268, 702, 1, 3, 8, 17, 2, 7, 3, 8, 42, 58),
			makeHist(36, 707, 268, 1, 0, 14, 7, 5, 2, 6, 3, 58, 42),
			makeHist(32, 268, 703, 0, 1, 9, 14, 2, 5, 4, 6, 44, 56),
		},
		AwayLast5All: []HistoricalMatchStat{
			makeHist(40, 711, 2930, 0, 3, 6, 18, 2, 8, 2, 8, 38, 62),
			makeHist(45, 2930, 716, 2, 0, 19, 5, 8, 1, 9, 2, 64, 36),
			makeHist(41, 712, 2930, 1, 2, 8, 16, 3, 6, 3, 7, 41, 59),
			makeHist(46, 2930, 717, 3, 0, 20, 6, 9, 2, 8, 2, 63, 37),
			makeHist(42, 713, 2930, 0, 2, 7, 17, 2, 7, 3, 7, 40, 60),
		},
	}

	// 3. Матч-ловушка: аутсайдер на кураже (12 очков в 5 матчах) -> должен получить Veto!
	trapMatch := juvMonza
	trapMatch.Match.FixtureID = 103
	trapMatch.AwayLast5All = []HistoricalMatchStat{
		makeHist(50, 888, 1628, 0, 2, 10, 12, 3, 5, 4, 5, 50, 50),
		makeHist(51, 1628, 883, 2, 0, 14, 8, 6, 2, 6, 3, 55, 45),
		makeHist(52, 887, 1628, 1, 2, 11, 12, 4, 5, 5, 5, 50, 50),
		makeHist(53, 1628, 882, 3, 1, 15, 7, 6, 2, 6, 3, 56, 44),
		makeHist(54, 886, 1628, 2, 0, 14, 6, 5, 2, 6, 2, 57, 43),
	}

	// 4. Мусорный кэф 1.12 -> вообще не попадает в кандидаты
	trashOdds := juvMonza
	trashOdds.Match.FixtureID = 104
	trashOdds.Match.OddsHome = 1.12

	scored := Evaluate1X2Candidates([]Match1X2Context{juvMonza, awayFavNoH2H, trapMatch, trashOdds}, cfg)

	if len(scored) != 3 {
		t.Fatalf("expected 3 evaluated options (trash 1.12 excluded), got %d", len(scored))
	}

	// Первые два не должны быть под вето и должны иметь Score >= 75
	if scored[0].Vetoed || scored[0].Option.Score < 75 {
		t.Fatalf("expected top option score >= 75 without veto, got veto=%v score=%.1f (%s)", scored[0].Vetoed, scored[0].Option.Score, scored[0].VetoReason)
	}
	if scored[1].Vetoed || scored[1].Option.Score < 75 {
		t.Fatalf("expected second option (away fav without H2H) score >= 75 without veto, got veto=%v score=%.1f (%s)", scored[1].Vetoed, scored[1].Option.Score, scored[1].VetoReason)
	}
	// Третий (ловушка) обязан быть под вето
	if !scored[2].Vetoed || scored[2].Option.Match.FixtureID != 103 {
		t.Fatalf("expected trap match 103 to be vetoed, got fixture=%d veto=%v", scored[2].Option.Match.FixtureID, scored[2].Vetoed)
	}

	// Проверяем Двойник дня (2 матча)
	dbl, err := BuildDailyDouble1X2(scored, cfg, nil)
	if err != nil {
		t.Fatalf("BuildDailyDouble1X2 error: %v", err)
	}
	if len(dbl.Selections) != 2 {
		t.Fatalf("expected 2 selections in daily double, got %d", len(dbl.Selections))
	}
}

func TestBuildExpress1X2_TrimsToMax5AndRequiresMin3(t *testing.T) {
	cfg := DefaultExpress1X2Config()
	var scored []Scored1X2Option
	for i := 1; i <= 7; i++ {
		scored = append(scored, Scored1X2Option{
			Option: ExpressSelectionOption{
				Match: ExpressCandidateMatch{
					FixtureID:  i,
					StartingAt: time.Now().Add(time.Duration(i) * time.Hour),
				},
				Selection: "1",
				Odds:      1.40,
				Score:     90.0 - float64(i),
			},
		})
	}

	plan, err := BuildExpress1X2(scored, cfg)
	if err != nil {
		t.Fatalf("BuildExpress1X2 error: %v", err)
	}
	if len(plan.Selections) != 5 {
		t.Fatalf("expected max 5 legs, got %d", len(plan.Selections))
	}

	// Проверяем что при 2 матчах возвращается ошибка (мин 3)
	_, err = BuildExpress1X2(scored[:2], cfg)
	if err == nil {
		t.Fatalf("expected error when fewer than 3 legs qualify")
	}
}

func TestBuildSmartExpressFromContexts_RealStatsAndMarketDiversity(t *testing.T) {
	// Матч 1: уверенный 1X2 (П1)
	m1 := Match1X2Context{
		Match: ExpressCandidateMatch{
			FixtureID: 201, LeagueID: 384, HomeTeamID: 1, AwayTeamID: 2,
			HomeTeamRu: "Ювентус", AwayTeamRu: "Монца",
			OddsHome: 1.40, OddsDraw: 4.60, OddsAway: 7.50,
			HomeFormRank: 3, AwayFormRank: 16,
			StartingAt: time.Now().Add(10 * time.Hour),
		},
		HomeLast5Home: []HistoricalMatchStat{
			makeHist(1, 1, 90, 2, 0, 17, 6, 7, 2, 7, 2, 61, 39),
			makeHist(2, 1, 91, 3, 0, 19, 5, 8, 1, 8, 2, 63, 37),
			makeHist(3, 1, 92, 2, 0, 16, 7, 6, 2, 6, 3, 60, 40),
			makeHist(4, 1, 93, 2, 1, 15, 7, 6, 2, 7, 3, 59, 41),
			makeHist(5, 1, 94, 1, 0, 14, 6, 5, 2, 6, 2, 58, 42),
		},
		AwayLast5Away: []HistoricalMatchStat{
			makeHist(6, 80, 2, 2, 0, 16, 6, 6, 2, 7, 2, 60, 40),
			makeHist(7, 81, 2, 3, 0, 18, 5, 7, 1, 8, 2, 62, 38),
			makeHist(8, 82, 2, 2, 1, 15, 7, 6, 2, 6, 3, 58, 42),
			makeHist(9, 83, 2, 1, 0, 14, 6, 5, 2, 6, 2, 57, 43),
			makeHist(10, 84, 2, 2, 0, 16, 5, 6, 1, 7, 2, 59, 41),
		},
		HomeLast5All: []HistoricalMatchStat{
			makeHist(1, 1, 90, 2, 0, 17, 6, 7, 2, 7, 2, 61, 39),
			makeHist(2, 1, 91, 3, 0, 19, 5, 8, 1, 8, 2, 63, 37),
			makeHist(3, 1, 92, 2, 0, 16, 7, 6, 2, 6, 3, 60, 40),
			makeHist(4, 1, 93, 2, 1, 15, 7, 6, 2, 7, 3, 59, 41),
			makeHist(5, 1, 94, 1, 0, 14, 6, 5, 2, 6, 2, 58, 42),
		},
		AwayLast5All: []HistoricalMatchStat{
			makeHist(6, 80, 2, 2, 0, 16, 6, 6, 2, 7, 2, 60, 40),
			makeHist(7, 81, 2, 3, 0, 18, 5, 7, 1, 8, 2, 62, 38),
			makeHist(8, 82, 2, 2, 1, 15, 7, 6, 2, 6, 3, 58, 42),
			makeHist(9, 83, 2, 1, 0, 14, 6, 5, 2, 6, 2, 57, 43),
			makeHist(10, 84, 2, 2, 0, 16, 5, 6, 1, 7, 2, 59, 41),
		},
	}

	// Матч 2: результативный матч (ТБ 2.5 / ОЗ)
	m2 := Match1X2Context{
		Match: ExpressCandidateMatch{
			FixtureID: 202, LeagueID: 82, HomeTeamID: 3, AwayTeamID: 4,
			HomeTeamRu: "Айнтрахт", AwayTeamRu: "Штутгарт",
			OddsHome: 2.30, OddsDraw: 3.60, OddsAway: 2.80,
			OddsOver25: 1.62, OddsBTTSYes: 1.66,
			HomeFormRank: 5, AwayFormRank: 6,
			StartingAt: time.Now().Add(12 * time.Hour),
		},
		HomeLast5Home: []HistoricalMatchStat{
			makeHist(11, 3, 95, 3, 2, 15, 12, 6, 5, 6, 5, 52, 48),
			makeHist(12, 3, 96, 2, 2, 14, 11, 5, 5, 5, 5, 51, 49),
			makeHist(13, 3, 97, 3, 1, 16, 10, 7, 4, 6, 4, 54, 46),
			makeHist(14, 3, 98, 2, 1, 13, 11, 5, 4, 5, 5, 50, 50),
			makeHist(15, 3, 99, 4, 1, 18, 9, 8, 4, 7, 4, 56, 44),
		},
		AwayLast5Away: []HistoricalMatchStat{
			makeHist(16, 85, 4, 2, 2, 13, 14, 5, 6, 5, 6, 49, 51),
			makeHist(17, 86, 4, 3, 2, 15, 13, 6, 5, 6, 5, 51, 49),
			makeHist(18, 87, 4, 1, 3, 11, 15, 4, 6, 4, 6, 47, 53),
			makeHist(19, 88, 4, 2, 1, 12, 12, 5, 5, 5, 5, 50, 50),
			makeHist(20, 89, 4, 2, 3, 13, 15, 5, 6, 5, 6, 48, 52),
		},
		HomeLast5All: []HistoricalMatchStat{
			makeHist(11, 3, 95, 3, 2, 15, 12, 6, 5, 6, 5, 52, 48),
			makeHist(12, 3, 96, 2, 2, 14, 11, 5, 5, 5, 5, 51, 49),
			makeHist(13, 3, 97, 3, 1, 16, 10, 7, 4, 6, 4, 54, 46),
			makeHist(14, 3, 98, 2, 1, 13, 11, 5, 4, 5, 5, 50, 50),
			makeHist(15, 3, 99, 4, 1, 18, 9, 8, 4, 7, 4, 56, 44),
		},
		AwayLast5All: []HistoricalMatchStat{
			makeHist(16, 85, 4, 2, 2, 13, 14, 5, 6, 5, 6, 49, 51),
			makeHist(17, 86, 4, 3, 2, 15, 13, 6, 5, 6, 5, 51, 49),
			makeHist(18, 87, 4, 1, 3, 11, 15, 4, 6, 4, 6, 47, 53),
			makeHist(19, 88, 4, 2, 1, 12, 12, 5, 5, 5, 5, 50, 50),
			makeHist(20, 89, 4, 2, 3, 13, 15, 5, 6, 5, 6, 48, 52),
		},
	}

	// Матч 3: крепкий домашний 1X (непобедимы дома, кэф П1 2.15 -> 1X ~1.31)
	m3 := Match1X2Context{
		Match: ExpressCandidateMatch{
			FixtureID: 203, LeagueID: 8, HomeTeamID: 5, AwayTeamID: 6,
			HomeTeamRu: "Астон Вилла", AwayTeamRu: "Фулхэм",
			OddsHome: 2.15, OddsDraw: 3.40, OddsAway: 3.40,
			Odds1X: 1.32,
			HomeFormRank: 6, AwayFormRank: 12,
			StartingAt: time.Now().Add(14 * time.Hour),
		},
		HomeLast5Home: []HistoricalMatchStat{
			makeHist(21, 5, 70, 2, 1, 14, 9, 5, 3, 6, 4, 54, 46),
			makeHist(22, 5, 71, 1, 1, 13, 10, 4, 3, 5, 4, 52, 48),
			makeHist(23, 5, 72, 2, 0, 15, 8, 6, 2, 6, 3, 55, 45),
			makeHist(24, 5, 73, 1, 0, 12, 9, 4, 3, 5, 4, 51, 49),
			makeHist(25, 5, 74, 2, 0, 14, 8, 5, 2, 6, 3, 54, 46),
		},
		AwayLast5Away: []HistoricalMatchStat{
			makeHist(26, 75, 6, 1, 0, 13, 8, 5, 2, 5, 3, 53, 47),
			makeHist(27, 76, 6, 2, 1, 14, 9, 5, 3, 6, 4, 54, 46),
			makeHist(28, 77, 6, 1, 1, 12, 10, 4, 3, 5, 4, 51, 49),
			makeHist(29, 78, 6, 2, 0, 15, 7, 6, 2, 6, 3, 56, 44),
			makeHist(30, 79, 6, 0, 0, 11, 9, 3, 3, 4, 4, 50, 50),
		},
		HomeLast5All: []HistoricalMatchStat{
			makeHist(21, 5, 70, 2, 1, 14, 9, 5, 3, 6, 4, 54, 46),
			makeHist(22, 5, 71, 1, 1, 13, 10, 4, 3, 5, 4, 52, 48),
			makeHist(23, 5, 72, 2, 0, 15, 8, 6, 2, 6, 3, 55, 45),
			makeHist(24, 5, 73, 1, 0, 12, 9, 4, 3, 5, 4, 51, 49),
			makeHist(25, 5, 74, 2, 0, 14, 8, 5, 2, 6, 3, 54, 46),
		},
		AwayLast5All: []HistoricalMatchStat{
			makeHist(26, 75, 6, 1, 0, 13, 8, 5, 2, 5, 3, 53, 47),
			makeHist(27, 76, 6, 2, 1, 14, 9, 5, 3, 6, 4, 54, 46),
			makeHist(28, 77, 6, 1, 1, 12, 10, 4, 3, 5, 4, 51, 49),
			makeHist(29, 78, 6, 2, 0, 15, 7, 6, 2, 6, 3, 56, 44),
			makeHist(30, 79, 6, 0, 0, 11, 9, 3, 3, 4, 4, 50, 50),
		},
	}

	plan, err := BuildSmartExpressFromContexts([]Match1X2Context{m1, m2, m3})
	if err != nil {
		t.Fatalf("BuildSmartExpressFromContexts error: %v", err)
	}
	if len(plan.Selections) != 3 {
		t.Fatalf("expected 3 selections, got %d", len(plan.Selections))
	}

	markets := make(map[string]bool)
	for _, s := range plan.Selections {
		markets[string(s.MarketKey)] = true
	}
	if len(markets) < 2 {
		t.Fatalf("expected mixed markets in Smart Express, got only %v", markets)
	}
}

func TestEvaluate1X2Candidates_SidelinedKeyPlayersVetoAndBoost(t *testing.T) {
	cfg := DefaultExpress1X2Config()
	base := Match1X2Context{
		Match: ExpressCandidateMatch{
			FixtureID: 301, LeagueID: 8, HomeTeamID: 1, AwayTeamID: 2,
			HomeTeamRu: "Арсенал", AwayTeamRu: "Бёрнли",
			OddsHome: 1.35, OddsDraw: 5.00, OddsAway: 8.50,
			HomeFormRank: 2, AwayFormRank: 18,
			StartingAt: time.Now().Add(20 * time.Hour),
		},
		HomeLast5Home: []HistoricalMatchStat{
			makeHist(1, 1, 90, 2, 0, 17, 6, 7, 2, 7, 2, 61, 39),
			makeHist(2, 1, 91, 3, 0, 19, 5, 8, 1, 8, 2, 63, 37),
			makeHist(3, 1, 92, 2, 0, 16, 7, 6, 2, 6, 3, 60, 40),
			makeHist(4, 1, 93, 2, 1, 15, 7, 6, 2, 7, 3, 59, 41),
			makeHist(5, 1, 94, 1, 0, 14, 6, 5, 2, 6, 2, 58, 42),
		},
		AwayLast5Away: []HistoricalMatchStat{
			makeHist(6, 80, 2, 2, 0, 16, 6, 6, 2, 7, 2, 60, 40),
			makeHist(7, 81, 2, 3, 0, 18, 5, 7, 1, 8, 2, 62, 38),
			makeHist(8, 82, 2, 2, 1, 15, 7, 6, 2, 6, 3, 58, 42),
			makeHist(9, 83, 2, 1, 0, 14, 6, 5, 2, 6, 2, 57, 43),
			makeHist(10, 84, 2, 2, 0, 16, 5, 6, 1, 7, 2, 59, 41),
		},
		HomeLast5All: []HistoricalMatchStat{
			makeHist(1, 1, 90, 2, 0, 17, 6, 7, 2, 7, 2, 61, 39),
			makeHist(2, 1, 91, 3, 0, 19, 5, 8, 1, 8, 2, 63, 37),
			makeHist(3, 1, 92, 2, 0, 16, 7, 6, 2, 6, 3, 60, 40),
			makeHist(4, 1, 93, 2, 1, 15, 7, 6, 2, 7, 3, 59, 41),
			makeHist(5, 1, 94, 1, 0, 14, 6, 5, 2, 6, 2, 58, 42),
		},
		AwayLast5All: []HistoricalMatchStat{
			makeHist(6, 80, 2, 2, 0, 16, 6, 6, 2, 7, 2, 60, 40),
			makeHist(7, 81, 2, 3, 0, 18, 5, 7, 1, 8, 2, 62, 38),
			makeHist(8, 82, 2, 2, 1, 15, 7, 6, 2, 6, 3, 58, 42),
			makeHist(9, 83, 2, 1, 0, 14, 6, 5, 2, 6, 2, 57, 43),
			makeHist(10, 84, 2, 2, 0, 16, 5, 6, 1, 7, 2, 59, 41),
		},
	}

	// Сценарий А: у фаворита вылетели 3 игрока основы -> обязан получить Veto
	favCrisis := base
	favCrisis.Match.FixtureID = 302
	favCrisis.HomeKeySidelined = 3
	favCrisis.AwayKeySidelined = 0

	// Сценарий Б: у аутсайдера вылетели 3 игрока основы -> бонус к Score
	undCrisis := base
	undCrisis.Match.FixtureID = 303
	undCrisis.HomeKeySidelined = 0
	undCrisis.AwayKeySidelined = 3

	res := Evaluate1X2Candidates([]Match1X2Context{base, favCrisis, undCrisis}, cfg)
	var byID = map[int]Scored1X2Option{}
	for _, r := range res {
		byID[r.Option.Match.FixtureID] = r
	}

	if !byID[302].Vetoed {
		t.Fatalf("expected favorite with 3 key sidelined players to be vetoed")
	}
	if byID[303].Breakdown.SidelinedAdj <= 0 {
		t.Fatalf("expected positive SidelinedAdj when underdog misses 3 key starters, got %.1f", byID[303].Breakdown.SidelinedAdj)
	}
}
