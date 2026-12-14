package analytics

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/Pastir/footballdata/prediction"
	"github.com/jackc/pgx/v4/pgxpool"
)

// HistoricalMatchStat хранит результат и детальную статистику одного завершённого матча
// для расчёта 8-факторной модели 1X2 и обновлённого Смарт-Экспресса.
type HistoricalMatchStat struct {
	FixtureID   int
	StartingAt  time.Time
	HomeTeamID  int
	AwayTeamID  int
	HomeGoals   int
	AwayGoals   int
	HomeShots   float64
	AwayShots   float64
	HomeSOT     float64
	AwaySOT     float64
	HomeCorners float64
	AwayCorners float64
	HomePoss    float64
	AwayPoss    float64
	HasStats    bool
}

// Match1X2Context объединяет все 6 исторических срезов (дом/выезд/общие/H2H) и кадровые потери для одного матча.
type Match1X2Context struct {
	Match              ExpressCandidateMatch
	VenueH2H           []HistoricalMatchStat // До 5 последних очных на поле хозяев (за 5 сезонов)
	AllH2H             []HistoricalMatchStat // До 5 последних очных на любом поле (за 5 сезонов)
	HomeLast5Home      []HistoricalMatchStat // Последние 5 домашних матчей хозяев
	AwayLast5Away      []HistoricalMatchStat // Последние 5 выездных матчей гостей
	HomeLast5All       []HistoricalMatchStat // Последние 5 матчей хозяев всего
	AwayLast5All       []HistoricalMatchStat // Последние 5 матчей гостей всего
	HomeSidelinedTotal int                   // Всего отсутствующих игроков у хозяев (травмы/дисквалификации)
	HomeKeySidelined   int                   // Вылетевших игроков основы у хозяев (>= 5 выходов в старте за 120 дней)
	AwaySidelinedTotal int                   // Всего отсутствующих игроков у гостей
	AwayKeySidelined   int                   // Вылетевших игроков основы у гостей
}

// Express1X2Config задаёт пороги и коридор коэффициентов для 8-факторной модели 1X2.
type Express1X2Config struct {
	MinOdds        float64 // Минимальный кэф на исход (по умолчанию 1.25 — без мусорных 1.08)
	MaxOdds        float64 // Максимальный кэф на исход (по умолчанию 1.80 — без лотерейных 2.10)
	MinScore       float64 // Порог надёжности для Экспресса 1X2 (по умолчанию 70.0)
	DoubleMinScore float64 // Порог надёжности для Двойника дня 1X2 (по умолчанию 72.0)
	MinLegs        int     // Минимум матчей в Экспрессе 1X2 (3)
	MaxLegs        int     // Максимум матчей в Экспрессе 1X2 (5)
}

// DefaultExpress1X2Config возвращает базовые параметры модели.
func DefaultExpress1X2Config() Express1X2Config {
	return Express1X2Config{
		MinOdds:        1.25,
		MaxOdds:        1.80,
		MinScore:       70.0,
		DoubleMinScore: 72.0,
		MinLegs:        3,
		MaxLegs:        5,
	}
}

// FactorBreakdown хранит пофакторную раскладку (0..100) для прозрачной диагностики и бэктеста.
type FactorBreakdown struct {
	VenueH2H       float64 `json:"venue_h2h"`
	FavVenueForm   float64 `json:"fav_venue_form"`
	UndVenueWeak   float64 `json:"und_venue_weak"`
	AllH2H         float64 `json:"all_h2h"`
	FavOverallForm float64 `json:"fav_overall_form"`
	UndOverallWeak float64 `json:"und_overall_weak"`
	StatsDominance float64 `json:"stats_dominance"`
	TableAndOdds   float64 `json:"table_and_odds"`
	SidelinedAdj   float64 `json:"sidelined_adj"`
}

// Scored1X2Option — результат оценки одного исхода (П1 или П2) по 8-факторной модели.
type Scored1X2Option struct {
	Option     ExpressSelectionOption
	Breakdown  FactorBreakdown
	Vetoed     bool
	VetoReason string
}

type teamSliceSummary struct {
	Matches      int
	Wins         int
	Draws        int
	Losses       int
	Points       int
	GoalsFor     int
	GoalsAgainst int
	AvgShotsFor  float64
	AvgShotsAg   float64
	AvgSOTFor    float64
	AvgSOTAg     float64
	AvgCornFor   float64
	AvgCornAg    float64
	AvgPossFor   float64
	AvgPossAg    float64
	StatsMatches int
	ConsecLosses int
	ConsecUnbeat int
}

func summarizeForTeam(matches []HistoricalMatchStat, teamID int) teamSliceSummary {
	var s teamSliceSummary
	s.Matches = len(matches)
	if s.Matches == 0 {
		return s
	}

	var sumShotsF, sumShotsA, sumSOTF, sumSOTA, sumCornF, sumCornA, sumPossF, sumPossA float64
	lossStreakOpen := true
	unbeatStreakOpen := true

	for _, m := range matches {
		var gf, ga int
		var shF, shA, sotF, sotA, crF, crA, psF, psA float64

		if m.HomeTeamID == teamID {
			gf, ga = m.HomeGoals, m.AwayGoals
			shF, shA = m.HomeShots, m.AwayShots
			sotF, sotA = m.HomeSOT, m.AwaySOT
			crF, crA = m.HomeCorners, m.AwayCorners
			psF, psA = m.HomePoss, m.AwayPoss
		} else {
			gf, ga = m.AwayGoals, m.HomeGoals
			shF, shA = m.AwayShots, m.HomeShots
			sotF, sotA = m.AwaySOT, m.HomeSOT
			crF, crA = m.AwayCorners, m.HomeCorners
			psF, psA = m.AwayPoss, m.HomePoss
		}

		s.GoalsFor += gf
		s.GoalsAgainst += ga
		switch {
		case gf > ga:
			s.Wins++
			s.Points += 3
			lossStreakOpen = false
			if unbeatStreakOpen {
				s.ConsecUnbeat++
			}
		case gf == ga:
			s.Draws++
			s.Points++
			lossStreakOpen = false
			if unbeatStreakOpen {
				s.ConsecUnbeat++
			}
		default:
			s.Losses++
			unbeatStreakOpen = false
			if lossStreakOpen {
				s.ConsecLosses++
			}
		}

		if m.HasStats {
			s.StatsMatches++
			sumShotsF += shF
			sumShotsA += shA
			sumSOTF += sotF
			sumSOTA += sotA
			sumCornF += crF
			sumCornA += crA
			sumPossF += psF
			sumPossA += psA
		}
	}

	if s.StatsMatches > 0 {
		n := float64(s.StatsMatches)
		s.AvgShotsFor = sumShotsF / n
		s.AvgShotsAg = sumShotsA / n
		s.AvgSOTFor = sumSOTF / n
		s.AvgSOTAg = sumSOTA / n
		s.AvgCornFor = sumCornF / n
		s.AvgCornAg = sumCornA / n
		s.AvgPossFor = sumPossF / n
		s.AvgPossAg = sumPossA / n
	}

	return s
}

func (s teamSliceSummary) pointsRate() float64 {
	if s.Matches == 0 {
		return 0.5
	}
	return float64(s.Points) / float64(s.Matches*3)
}

func (s teamSliceSummary) goalDiffPerMatch() float64 {
	if s.Matches == 0 {
		return 0
	}
	return float64(s.GoalsFor-s.GoalsAgainst) / float64(s.Matches)
}

// strengthNorm переводит показатели команды в [0..1] (для фаворита: чем сильнее, тем ближе к 1).
func strengthNorm(s teamSliceSummary) float64 {
	if s.Matches == 0 {
		return 0.5
	}
	ptsRate := s.pointsRate()
	gdNorm := clamp((s.goalDiffPerMatch()+2.0)/4.0, 0, 1)
	return clamp(0.75*ptsRate+0.25*gdNorm, 0, 1)
}

// weaknessNorm переводит показатели аутсайдера в [0..1] (чем слабее аутсайдер, тем ближе к 1).
func weaknessNorm(s teamSliceSummary) float64 {
	if s.Matches == 0 {
		return 0.5
	}
	lossRate := 1.0 - s.pointsRate()
	gdWeak := clamp((-s.goalDiffPerMatch()+2.0)/4.0, 0, 1)
	return clamp(0.75*lossRate+0.25*gdWeak, 0, 1)
}

// statsDominanceNorm оценивает статистическое превосходство фаворита (удары, створ, угловые, владение) в [0..1].
func statsDominanceNorm(favVenue, undVenue, favAll, undAll, h2hVenue, h2hAll teamSliceSummary) float64 {
	// Собираем недавний профиль фаворита и аутсайдера (приоритет дом/выезд, fallback на общий)
	fav := favVenue
	if fav.StatsMatches < 2 && favAll.StatsMatches > fav.StatsMatches {
		fav = favAll
	}
	und := undVenue
	if und.StatsMatches < 2 && undAll.StatsMatches > und.StatsMatches {
		und = undAll
	}

	recentScore := 0.5
	hasRecent := fav.StatsMatches > 0 && und.StatsMatches > 0
	if hasRecent {
		// Ожидаемый перевес в створе, ударах, угловых и владении
		sotEdge := (fav.AvgSOTFor - fav.AvgSOTAg) - (und.AvgSOTFor - und.AvgSOTAg)
		shotsEdge := (fav.AvgShotsFor - fav.AvgShotsAg) - (und.AvgShotsFor - und.AvgShotsAg)
		cornEdge := (fav.AvgCornFor - fav.AvgCornAg) - (und.AvgCornFor - und.AvgCornAg)
		possEdge := fav.AvgPossFor - und.AvgPossFor

		sotNorm := clamp((sotEdge+3.0)/8.0, 0, 1)     // +5 SOT net diff -> 1.0
		shotsNorm := clamp((shotsEdge+6.0)/16.0, 0, 1) // +10 shots net diff -> 1.0
		cornNorm := clamp((cornEdge+3.0)/8.0, 0, 1)    // +5 corners net diff -> 1.0
		possNorm := clamp((possEdge+10.0)/30.0, 0, 1)  // +20% poss diff -> 1.0

		recentScore = 0.40*sotNorm + 0.25*shotsNorm + 0.20*cornNorm + 0.15*possNorm
	}

	// Очный статистический перевес (приоритет H2H на этой арене, затем общий H2H)
	h2h := h2hVenue
	if h2h.StatsMatches < 2 && h2hAll.StatsMatches > h2h.StatsMatches {
		h2h = h2hAll
	}

	if h2h.StatsMatches > 0 {
		sotEdge := h2h.AvgSOTFor - h2h.AvgSOTAg
		shotsEdge := h2h.AvgShotsFor - h2h.AvgShotsAg
		cornEdge := h2h.AvgCornFor - h2h.AvgCornAg
		possEdge := h2h.AvgPossFor - h2h.AvgPossAg

		sotNorm := clamp((sotEdge+2.0)/6.0, 0, 1)
		shotsNorm := clamp((shotsEdge+4.0)/12.0, 0, 1)
		cornNorm := clamp((cornEdge+2.0)/6.0, 0, 1)
		possNorm := clamp((possEdge+10.0)/30.0, 0, 1)

		h2hScore := 0.40*sotNorm + 0.25*shotsNorm + 0.20*cornNorm + 0.15*possNorm
		if !hasRecent {
			return h2hScore
		}
		// Чем больше очных со статой (до 3), тем выше их доля (максимум 40%)
		h2hShare := 0.40 * math.Min(float64(h2h.StatsMatches)/3.0, 1.0)
		return (1.0-h2hShare)*recentScore + h2hShare*h2hScore
	}

	return recentScore
}

// Evaluate1X2Candidates оценивает оба направления (П1 и П2) для каждого матча по 8-факторной модели.
func Evaluate1X2Candidates(contexts []Match1X2Context, cfg Express1X2Config) []Scored1X2Option {
	if cfg.MinOdds <= 0 {
		cfg = DefaultExpress1X2Config()
	}

	var results []Scored1X2Option
	for _, mc := range contexts {
		// Проверяем П1 (домашний фаворит)
		if mc.Match.OddsHome >= cfg.MinOdds && mc.Match.OddsHome <= cfg.MaxOdds {
			results = append(results, scoreSingle1X2Side(mc, "1", cfg))
		}
		// Проверяем П2 (выездной фаворит)
		if mc.Match.OddsAway >= cfg.MinOdds && mc.Match.OddsAway <= cfg.MaxOdds {
			results = append(results, scoreSingle1X2Side(mc, "2", cfg))
		}
	}

	sort.SliceStable(results, func(i, j int) bool {
		if results[i].Vetoed != results[j].Vetoed {
			return !results[i].Vetoed
		}
		if results[i].Option.Score != results[j].Option.Score {
			return results[i].Option.Score > results[j].Option.Score
		}
		return results[i].Option.Odds < results[j].Option.Odds
	})

	return results
}

func scoreSingle1X2Side(mc Match1X2Context, selection string, cfg Express1X2Config) Scored1X2Option {
	m := mc.Match
	isHomeFav := (selection == "1")

	favID := m.HomeTeamID
	undID := m.AwayTeamID
	favRank := m.HomeFormRank
	undRank := m.AwayFormRank
	odds := m.OddsHome
	favVenueSlice := mc.HomeLast5Home
	undVenueSlice := mc.AwayLast5Away
	favAllSlice := mc.HomeLast5All
	undAllSlice := mc.AwayLast5All

	if !isHomeFav {
		favID = m.AwayTeamID
		undID = m.HomeTeamID
		favRank = m.AwayFormRank
		undRank = m.HomeFormRank
		odds = m.OddsAway
		favVenueSlice = mc.AwayLast5Away
		undVenueSlice = mc.HomeLast5Home
		favAllSlice = mc.AwayLast5All
		undAllSlice = mc.HomeLast5All
	}

	venueH2H := summarizeForTeam(mc.VenueH2H, favID)
	allH2H := summarizeForTeam(mc.AllH2H, favID)
	favVenue := summarizeForTeam(favVenueSlice, favID)
	undVenue := summarizeForTeam(undVenueSlice, undID)
	favAll := summarizeForTeam(favAllSlice, favID)
	undAll := summarizeForTeam(undAllSlice, undID)

	out := Scored1X2Option{
		Option: ExpressSelectionOption{
			Match:      m,
			MarketKey:  prediction.MarketKey1X2,
			MarketName: "Победа в матче (1X2)",
			Selection:  selection,
			Odds:       odds,
		},
	}

	// --- Жёсткие стоп-фильтры (Veto / Красные флаги) ---
	if favAll.Matches < 3 || undAll.Matches < 3 {
		out.Vetoed = true
		out.VetoReason = "недостаточно сыгранных матчей в текущем срезе (<3)"
		return out
	}
	if favAll.Matches >= 4 && favAll.Points < 7 {
		out.Vetoed = true
		out.VetoReason = fmt.Sprintf("спад фаворита: всего %d очков в последних %d матчах", favAll.Points, favAll.Matches)
		return out
	}
	if favAll.ConsecLosses >= 2 {
		out.Vetoed = true
		out.VetoReason = fmt.Sprintf("фаворит проиграл %d матча подряд", favAll.ConsecLosses)
		return out
	}
	if undAll.Matches >= 4 && undAll.Points >= 10 {
		out.Vetoed = true
		out.VetoReason = fmt.Sprintf("аутсайдер на кураже: %d очков в последних %d матчах", undAll.Points, undAll.Matches)
		return out
	}
	if undAll.ConsecUnbeat >= 4 && undAll.Wins >= 2 {
		out.Vetoed = true
		out.VetoReason = fmt.Sprintf("аутсайдер не проигрывает %d матча подряд", undAll.ConsecUnbeat)
		return out
	}
	if allH2H.Matches >= 3 && allH2H.Wins < 2 && float64(allH2H.Wins)/float64(allH2H.Matches) < 0.4 {
		out.Vetoed = true
		out.VetoReason = fmt.Sprintf("неудобный соперник: %d побед в %d очных", allH2H.Wins, allH2H.Matches)
		return out
	}
	if venueH2H.Matches >= 3 && venueH2H.Wins == 0 {
		out.Vetoed = true
		out.VetoReason = fmt.Sprintf("0 побед в %d последних очных на этой арене", venueH2H.Matches)
		return out
	}
	if favRank > 0 && undRank > 0 && favRank <= 6 && undRank <= 6 {
		out.Vetoed = true
		out.VetoReason = fmt.Sprintf("матч соседей по топ-6 (#%d vs #%d)", favRank, undRank)
		return out
	}

	// Кадровый стоп-фильтр (provider_fixtures_sidelined): если у фаворита вылетели >= 3 игроков основы
	favKeyOut, undKeyOut := mc.HomeKeySidelined, mc.AwayKeySidelined
	if !isHomeFav {
		favKeyOut, undKeyOut = mc.AwayKeySidelined, mc.HomeKeySidelined
	}
	if favKeyOut >= 3 && favKeyOut > undKeyOut+1 {
		out.Vetoed = true
		out.VetoReason = fmt.Sprintf("кадровый кризис фаворита: вылетели %d игроков основы", favKeyOut)
		return out
	}

	// --- Вариант А: перераспределение весов при малом количестве H2H (< 3) ---
	wVenueH2H := 15.0
	wFavVenue := 15.0
	wUndVenue := 15.0
	wAllH2H := 10.0
	wFavAll := 10.0
	wUndAll := 10.0
	wStats := 15.0
	wTableOdds := 10.0

	if venueH2H.Matches < 3 {
		ratio := float64(venueH2H.Matches) / 3.0
		unused := wVenueH2H * (1.0 - ratio)
		wVenueH2H *= ratio
		wFavVenue += unused * 0.40
		wUndVenue += unused * 0.40
		wStats += unused * 0.20
	}
	if allH2H.Matches < 3 {
		ratio := float64(allH2H.Matches) / 3.0
		unused := wAllH2H * (1.0 - ratio)
		wAllH2H *= ratio
		wFavAll += unused * 0.35
		wUndAll += unused * 0.35
		wStats += unused * 0.30
	}

	// --- Расчёт всех 8 факторов (0..1) ---
	f1VenueH2H := strengthNorm(venueH2H)
	f2FavVenue := strengthNorm(favVenue)
	f3UndVenue := weaknessNorm(undVenue)
	f4AllH2H := strengthNorm(allH2H)
	f5FavAll := strengthNorm(favAll)
	f6UndAll := weaknessNorm(undAll)
	f7Stats := statsDominanceNorm(favVenue, undVenue, favAll, undAll, venueH2H, allH2H)

	// Фактор 8: разрыв в таблице + рыночная вероятность (1/odds)
	rankGap := 0.0
	if favRank > 0 && undRank > 0 {
		rankGap = clamp(float64(undRank-favRank)/12.0, 0, 1)
	}
	impliedProb := 0.0
	if odds > 1.0 {
		// 1.25 -> 0.80, 1.80 -> 0.556; нормируем [0.55..0.80] -> [0..1]
		impliedProb = clamp(((1.0 / odds) - 0.55) / 0.25, 0, 1)
	}
	f8TableOdds := 0.55*rankGap + 0.45*impliedProb

	bd := FactorBreakdown{
		VenueH2H:       math.Round(f1VenueH2H*wVenueH2H*10) / 10,
		FavVenueForm:   math.Round(f2FavVenue*wFavVenue*10) / 10,
		UndVenueWeak:   math.Round(f3UndVenue*wUndVenue*10) / 10,
		AllH2H:         math.Round(f4AllH2H*wAllH2H*10) / 10,
		FavOverallForm: math.Round(f5FavAll*wFavAll*10) / 10,
		UndOverallWeak: math.Round(f6UndAll*wUndAll*10) / 10,
		StatsDominance: math.Round(f7Stats*wStats*10) / 10,
		TableAndOdds:   math.Round(f8TableOdds*wTableOdds*10) / 10,
	}

	// Кадровая поправка по вылетевшим игрокам основы (provider_fixtures_sidelined)
	sidelinedAdj := 0.0
	if favKeyOut >= 2 && favKeyOut > undKeyOut {
		sidelinedAdj = -math.Min(float64(favKeyOut-undKeyOut)*4.0, 10.0)
	} else if undKeyOut >= 2 && undKeyOut-favKeyOut >= 2 {
		sidelinedAdj = math.Min(float64(undKeyOut-favKeyOut-1)*3.0, 6.0)
	}
	bd.SidelinedAdj = sidelinedAdj

	totalScore := clamp(f1VenueH2H*wVenueH2H+
		f2FavVenue*wFavVenue+
		f3UndVenue*wUndVenue+
		f4AllH2H*wAllH2H+
		f5FavAll*wFavAll+
		f6UndAll*wUndAll+
		f7Stats*wStats+
		f8TableOdds*wTableOdds+
		sidelinedAdj, 0, 100)

	out.Breakdown = bd
	out.Option.Score = math.Round(totalScore*10) / 10
	out.Option.Reason = build1X2Reason(m, isHomeFav, favVenue, undVenue, venueH2H, allH2H, favKeyOut, undKeyOut)

	return out
}

func build1X2Reason(m ExpressCandidateMatch, isHomeFav bool, favVenue, undVenue, venueH2H, allH2H teamSliceSummary, favKeyOut, undKeyOut int) string {
	var parts []string

	if isHomeFav {
		parts = append(parts, fmt.Sprintf("Дома: %dВ-%dН-%dП (%d:%d)", favVenue.Wins, favVenue.Draws, favVenue.Losses, favVenue.GoalsFor, favVenue.GoalsAgainst))
		parts = append(parts, fmt.Sprintf("Выезд гостей: %dВ-%dН-%dП (%d:%d)", undVenue.Wins, undVenue.Draws, undVenue.Losses, undVenue.GoalsFor, undVenue.GoalsAgainst))
	} else {
		parts = append(parts, fmt.Sprintf("Выезд: %dВ-%dН-%dП (%d:%d)", favVenue.Wins, favVenue.Draws, favVenue.Losses, favVenue.GoalsFor, favVenue.GoalsAgainst))
		parts = append(parts, fmt.Sprintf("Дома у хозяев: %dВ-%dН-%dП (%d:%d)", undVenue.Wins, undVenue.Draws, undVenue.Losses, undVenue.GoalsFor, undVenue.GoalsAgainst))
	}

	if venueH2H.Matches >= 2 {
		parts = append(parts, fmt.Sprintf("H2H на этой арене: %d/%d побед", venueH2H.Wins, venueH2H.Matches))
	} else if allH2H.Matches >= 2 {
		parts = append(parts, fmt.Sprintf("H2H: %d/%d побед", allH2H.Wins, allH2H.Matches))
	}

	if favVenue.StatsMatches > 0 && undVenue.StatsMatches > 0 {
		parts = append(parts, fmt.Sprintf("В створ: %.1f vs %.1f", favVenue.AvgSOTFor, undVenue.AvgSOTFor))
	}
	if undKeyOut >= 2 {
		parts = append(parts, fmt.Sprintf("Потери соперника: %d основы", undKeyOut))
	}

	return strings.Join(parts, " · ")
}

// BuildExpress1X2 собирает Экспресс 1X2 из 3–5 самых надёжных исходов (если >5, урезает до топ-5).
func BuildExpress1X2(scored []Scored1X2Option, cfg Express1X2Config) (*SmartExpressPlan, error) {
	if cfg.MinLegs <= 0 {
		cfg = DefaultExpress1X2Config()
	}

	selected := pickTop1X2Legs(scored, cfg.MinScore, cfg.MaxLegs, nil)
	if len(selected) < cfg.MinLegs {
		return nil, fmt.Errorf("insufficient 1X2 candidates: got %d with score >= %.1f, need at least %d", len(selected), cfg.MinScore, cfg.MinLegs)
	}

	return assemble1X2Plan("🔥 ЭКСПРЕСС 1X2 • 8-ФАКТОРНАЯ МОДЕЛЬ", selected), nil
}

// BuildDailyDouble1X2 собирает Двойник дня 1X2 из 2 самых надёжных исходов.
func BuildDailyDouble1X2(scored []Scored1X2Option, cfg Express1X2Config, excludeFixtureIDs map[int]bool) (*SmartExpressPlan, error) {
	if cfg.DoubleMinScore <= 0 {
		cfg = DefaultExpress1X2Config()
	}

	selected := pickTop1X2Legs(scored, cfg.DoubleMinScore, 2, excludeFixtureIDs)
	// Если после исключения уже опубликованных не набралось 2, берём абсолютный топ-2 дня
	if len(selected) < 2 && len(excludeFixtureIDs) > 0 {
		selected = pickTop1X2Legs(scored, cfg.DoubleMinScore, 2, nil)
	}
	if len(selected) < 2 {
		return nil, fmt.Errorf("insufficient daily double 1X2 candidates: got %d with score >= %.1f, need 2", len(selected), cfg.DoubleMinScore)
	}

	return assemble1X2Plan("⚡ ДВОЙНИК ДНЯ 1X2 • ТОП-2 НАДЁЖНЫХ ИСХОДА", selected), nil
}

func pickTop1X2Legs(scored []Scored1X2Option, minScore float64, maxLegs int, exclude map[int]bool) []ExpressSelectionOption {
	var picked []ExpressSelectionOption
	seenFixture := make(map[int]bool)

	for _, sc := range scored {
		if sc.Vetoed || sc.Option.Score < minScore {
			continue
		}
		fid := sc.Option.Match.FixtureID
		if seenFixture[fid] {
			continue
		}
		if exclude != nil && exclude[fid] {
			continue
		}
		seenFixture[fid] = true
		picked = append(picked, sc.Option)
		if len(picked) >= maxLegs {
			break
		}
	}
	return picked
}

func assemble1X2Plan(title string, legs []ExpressSelectionOption) *SmartExpressPlan {
	sort.Slice(legs, func(i, j int) bool {
		return legs[i].Match.StartingAt.Before(legs[j].Match.StartingAt)
	})

	totalOdds := 1.0
	sumScore := 0.0
	for _, leg := range legs {
		totalOdds *= leg.Odds
		sumScore += leg.Score
	}
	totalOdds = math.Round(totalOdds*100) / 100
	avgScore := sumScore / float64(len(legs))
	confidence := math.Round((avgScore/10.0)*10) / 10

	return &SmartExpressPlan{
		Title:            title,
		TotalOdds:        totalOdds,
		Confidence:       confidence,
		ValueEdge:        math.Round((avgScore-65.0)*0.4*10) / 10,
		RecommendedStake: 1.0,
		Selections:       legs,
	}
}

// EnrichCandidatesWith1X2Context батч-загружает историю матчей (до 5 лет назад) и детальную статистику
// (удары, створ, угловые, владение) для всех команд-кандидатов без N+1 запросов.
// referenceTime позволяет использовать функцию как в бою (NOW), так и в бэктесте без утечки будущего!
func EnrichCandidatesWith1X2Context(ctx context.Context, pool *pgxpool.Pool, matches []ExpressCandidateMatch, referenceTime time.Time) ([]Match1X2Context, error) {
	if pool == nil {
		return nil, fmt.Errorf("pool is nil")
	}
	if len(matches) == 0 {
		return nil, nil
	}
	if referenceTime.IsZero() {
		referenceTime = time.Now().UTC()
	}

	teamIDSet := make(map[int]bool, len(matches)*2)
	teamIDs := make([]int, 0, len(matches)*2)
	for _, m := range matches {
		if !teamIDSet[m.HomeTeamID] {
			teamIDSet[m.HomeTeamID] = true
			teamIDs = append(teamIDs, m.HomeTeamID)
		}
		if !teamIDSet[m.AwayTeamID] {
			teamIDSet[m.AwayTeamID] = true
			teamIDs = append(teamIDs, m.AwayTeamID)
		}
	}

	// Загружаем все завершённые матчи этих команд за последние 5.5 лет до referenceTime
	sinceTime := referenceTime.AddDate(-5, -6, 0)
	query := `
SELECT pf.id,
       pf.starting_at,
       fh.participant_id AS home_id,
       fa.participant_id AS away_id,
       sh.goals AS home_goals,
       sa.goals AS away_goals
FROM provider_fixtures pf
JOIN provider_fixtures_participants fh ON fh.fixture_id = pf.id AND fh.location = 'home'
JOIN provider_fixtures_participants fa ON fa.fixture_id = pf.id AND fa.location = 'away'
JOIN provider_fixtures_scores sh ON sh.fixture_id = pf.id AND sh.participant_id = fh.participant_id AND sh.type_id = 1525
JOIN provider_fixtures_scores sa ON sa.fixture_id = pf.id AND sa.participant_id = fa.participant_id AND sa.type_id = 1525
WHERE (fh.participant_id = ANY($1) OR fa.participant_id = ANY($1))
  AND pf.state_id = 5
  AND pf.starting_at < $2
  AND pf.starting_at >= $3
ORDER BY pf.starting_at DESC`

	rows, err := pool.Query(ctx, query, teamIDs, referenceTime, sinceTime)
	if err != nil {
		return nil, fmt.Errorf("query historical matches for 1X2 context: %w", err)
	}
	defer rows.Close()

	// Индексируем матчи по командам и парам
	teamMatches := make(map[int][]HistoricalMatchStat, len(teamIDs))
	type pairKey struct{ a, b int }
	pairMatches := make(map[pairKey][]HistoricalMatchStat)

	var allLoaded []HistoricalMatchStat
	for rows.Next() {
		var hm HistoricalMatchStat
		if err := rows.Scan(&hm.FixtureID, &hm.StartingAt, &hm.HomeTeamID, &hm.AwayTeamID, &hm.HomeGoals, &hm.AwayGoals); err != nil {
			return nil, fmt.Errorf("scan historical match: %w", err)
		}
		allLoaded = append(allLoaded, hm)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows historical matches: %w", err)
	}

	// Собираем только те fixture_id, которые реально войдут в срезы (последние 5 дом/выезд/общие/H2H),
	// чтобы запрос статистики по provider_fixtures_statistics был компактным и мгновенным.
	neededFixtureSet := make(map[int]bool)

	for _, hm := range allLoaded {
		if teamIDSet[hm.HomeTeamID] {
			teamMatches[hm.HomeTeamID] = append(teamMatches[hm.HomeTeamID], hm)
		}
		if teamIDSet[hm.AwayTeamID] {
			teamMatches[hm.AwayTeamID] = append(teamMatches[hm.AwayTeamID], hm)
		}
		if teamIDSet[hm.HomeTeamID] && teamIDSet[hm.AwayTeamID] {
			k := pairKey{hm.HomeTeamID, hm.AwayTeamID}
			if k.a > k.b {
				k.a, k.b = k.b, k.a
			}
			pairMatches[k] = append(pairMatches[k], hm)
		}
	}

	contexts := make([]Match1X2Context, 0, len(matches))
	for _, m := range matches {
		mc := Match1X2Context{Match: m}
		cutoff := m.StartingAt
		if cutoff.IsZero() || cutoff.After(referenceTime) {
			cutoff = referenceTime
		}

		// Последние 5 общих и 5 домашних для хозяев
		for _, hm := range teamMatches[m.HomeTeamID] {
			if !hm.StartingAt.Before(cutoff) {
				continue
			}
			if len(mc.HomeLast5All) < 5 {
				mc.HomeLast5All = append(mc.HomeLast5All, hm)
				neededFixtureSet[hm.FixtureID] = true
			}
			if hm.HomeTeamID == m.HomeTeamID && len(mc.HomeLast5Home) < 5 {
				mc.HomeLast5Home = append(mc.HomeLast5Home, hm)
				neededFixtureSet[hm.FixtureID] = true
			}
			if len(mc.HomeLast5All) >= 5 && len(mc.HomeLast5Home) >= 5 {
				break
			}
		}

		// Последние 5 общих и 5 выездных для гостей
		for _, hm := range teamMatches[m.AwayTeamID] {
			if !hm.StartingAt.Before(cutoff) {
				continue
			}
			if len(mc.AwayLast5All) < 5 {
				mc.AwayLast5All = append(mc.AwayLast5All, hm)
				neededFixtureSet[hm.FixtureID] = true
			}
			if hm.AwayTeamID == m.AwayTeamID && len(mc.AwayLast5Away) < 5 {
				mc.AwayLast5Away = append(mc.AwayLast5Away, hm)
				neededFixtureSet[hm.FixtureID] = true
			}
			if len(mc.AwayLast5All) >= 5 && len(mc.AwayLast5Away) >= 5 {
				break
			}
		}

		// Очные встречи (до 5 общих и до 5 на поле хозяев за 5 сезонов)
		k := pairKey{m.HomeTeamID, m.AwayTeamID}
		if k.a > k.b {
			k.a, k.b = k.b, k.a
		}
		for _, hm := range pairMatches[k] {
			if !hm.StartingAt.Before(cutoff) {
				continue
			}
			if len(mc.AllH2H) < 5 {
				mc.AllH2H = append(mc.AllH2H, hm)
				neededFixtureSet[hm.FixtureID] = true
			}
			if hm.HomeTeamID == m.HomeTeamID && hm.AwayTeamID == m.AwayTeamID && len(mc.VenueH2H) < 5 {
				mc.VenueH2H = append(mc.VenueH2H, hm)
				neededFixtureSet[hm.FixtureID] = true
			}
			if len(mc.AllH2H) >= 5 && len(mc.VenueH2H) >= 5 {
				break
			}
		}

		contexts = append(contexts, mc)
	}

	// Батч-загрузка детальной статистики (42=удары, 86=створ, 34=угловые, 45=владение)
	if len(neededFixtureSet) > 0 {
		fixtureIDs := make([]int, 0, len(neededFixtureSet))
		for fid := range neededFixtureSet {
			fixtureIDs = append(fixtureIDs, fid)
		}

		type statPack struct {
			shots   float64
			sot     float64
			corners float64
			poss    float64
			present bool
		}
		type statKey struct{ fixtureID, teamID int }
		statsMap := make(map[statKey]statPack, len(fixtureIDs)*2)

		statQuery := `
SELECT fixture_id, participant_id, type_id, COALESCE(value, 0)::float8
FROM provider_fixtures_statistics
WHERE fixture_id = ANY($1)
  AND type_id IN (34, 42, 45, 86)`

		sRows, sErr := pool.Query(ctx, statQuery, fixtureIDs)
		if sErr == nil {
			defer sRows.Close()
			for sRows.Next() {
				var fid, tid, typeID int
				var val float64
				if err := sRows.Scan(&fid, &tid, &typeID, &val); err != nil {
					continue
				}
				sk := statKey{fid, tid}
				sp := statsMap[sk]
				sp.present = true
				switch typeID {
				case 42:
					sp.shots = val
				case 86:
					sp.sot = val
				case 34:
					sp.corners = val
				case 45:
					sp.poss = val
				}
				statsMap[sk] = sp
			}
		}

		applyStats := func(slice []HistoricalMatchStat) {
			for i := range slice {
				hs := statsMap[statKey{slice[i].FixtureID, slice[i].HomeTeamID}]
				as := statsMap[statKey{slice[i].FixtureID, slice[i].AwayTeamID}]
				if hs.present || as.present {
					slice[i].HasStats = true
					slice[i].HomeShots = hs.shots
					slice[i].AwayShots = as.shots
					slice[i].HomeSOT = hs.sot
					slice[i].AwaySOT = as.sot
					slice[i].HomeCorners = hs.corners
					slice[i].AwayCorners = as.corners
					slice[i].HomePoss = hs.poss
					slice[i].AwayPoss = as.poss
				}
			}
		}

		for i := range contexts {
			applyStats(contexts[i].VenueH2H)
			applyStats(contexts[i].AllH2H)
			applyStats(contexts[i].HomeLast5Home)
			applyStats(contexts[i].AwayLast5Away)
			applyStats(contexts[i].HomeLast5All)
			applyStats(contexts[i].AwayLast5All)
		}
	}

	// Батч-загрузка травм и дисквалификаций (provider_fixtures_sidelined) + определение игроков основы (>=5 стартов за 120 дней)
	candFixtureIDs := make([]int, 0, len(matches))
	for _, m := range matches {
		if m.FixtureID > 0 {
			candFixtureIDs = append(candFixtureIDs, m.FixtureID)
		}
	}
	if len(candFixtureIDs) > 0 {
		type sideKey struct{ fixtureID, teamID int }
		type sideCounts struct{ total, key int }
		sideMap := make(map[sideKey]sideCounts)

		sideQuery := `
WITH recent_starts AS (
    SELECT plu.player_id, plu.team_id, COUNT(DISTINCT plu.fixture_id) AS starts_cnt
    FROM provider_lineups plu
    JOIN provider_fixtures pf ON pf.id = plu.fixture_id
    WHERE plu.team_id = ANY($2)
      AND plu.type_id = 11
      AND pf.starting_at >= $3
      AND pf.starting_at < $4
    GROUP BY plu.player_id, plu.team_id
)
SELECT pfs.fixture_id,
       pfs.participant_id,
       COUNT(DISTINCT pfs.player_id) AS total_out,
       COUNT(DISTINCT CASE WHEN COALESCE(rs.starts_cnt, 0) >= 5 THEN pfs.player_id END) AS key_out
FROM provider_fixtures_sidelined pfs
LEFT JOIN recent_starts rs ON rs.player_id = pfs.player_id AND rs.team_id = pfs.participant_id
WHERE pfs.fixture_id = ANY($1)
GROUP BY pfs.fixture_id, pfs.participant_id`

		startsSince := referenceTime.AddDate(0, 0, -120)
		if sdRows, sdErr := pool.Query(ctx, sideQuery, candFixtureIDs, teamIDs, startsSince, referenceTime); sdErr == nil {
			defer sdRows.Close()
			for sdRows.Next() {
				var fid, tid, tot, key int
				if err := sdRows.Scan(&fid, &tid, &tot, &key); err == nil {
					sideMap[sideKey{fid, tid}] = sideCounts{total: tot, key: key}
				}
			}
		}

		for i := range contexts {
			hc := sideMap[sideKey{contexts[i].Match.FixtureID, contexts[i].Match.HomeTeamID}]
			ac := sideMap[sideKey{contexts[i].Match.FixtureID, contexts[i].Match.AwayTeamID}]
			contexts[i].HomeSidelinedTotal = hc.total
			contexts[i].HomeKeySidelined = hc.key
			contexts[i].AwaySidelinedTotal = ac.total
			contexts[i].AwayKeySidelined = ac.key
		}
	}

	return contexts, nil
}
