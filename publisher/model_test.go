package publisher_test

import (
	"testing"
	"time"

	"github.com/Pastir/footballdata/analytics"
	"github.com/Pastir/footballdata/publisher"
)

func TestPublication_IsTerminal(t *testing.T) {
	tests := []struct {
		status   publisher.PublicationStatus
		terminal bool
	}{
		{publisher.StatusDraft, false},
		{publisher.StatusScheduled, false},
		{publisher.StatusRendering, false},
		{publisher.StatusReady, false},
		{publisher.StatusFailed, false},
		{publisher.StatusPublished, true},
		{publisher.StatusCancelled, true},
	}

	for _, tt := range tests {
		pub := publisher.Publication{Status: tt.status}
		if got := pub.IsTerminal(); got != tt.terminal {
			t.Errorf("IsTerminal() for status %s = %v, expected %v", tt.status, got, tt.terminal)
		}
	}
}

func TestPublication_CanRetry(t *testing.T) {
	pub := publisher.Publication{
		Status:     publisher.StatusFailed,
		RetryCount: 1,
	}

	if !pub.CanRetry(3) {
		t.Errorf("expected CanRetry(3) to be true for RetryCount 1")
	}

	pub.RetryCount = 3
	if pub.CanRetry(3) {
		t.Errorf("expected CanRetry(3) to be false for RetryCount 3")
	}

	pub.Status = publisher.StatusPublished
	pub.RetryCount = 0
	if pub.CanRetry(3) {
		t.Errorf("expected CanRetry to be false for StatusPublished")
	}
}

func TestStorage_InterfaceCompliance(t *testing.T) {
	var _ publisher.Storage = (*publisher.PGStorage)(nil)
}

func TestPublication_CreationDefaults(t *testing.T) {
	now := time.Now()
	leagueID := 8
	roundID := 29

	pub := publisher.Publication{
		ChannelID:       -1001234567890,
		PublicationType: publisher.PubTypeRoundFixtures,
		LeagueID:        &leagueID,
		RoundID:         &roundID,
		Title:           "Premier League — Тур 29",
		MediaURL:        "/var/data/fixtures_29.png",
		MediaType:       publisher.MediaTypePhoto,
		Status:          publisher.StatusDraft,
		CreatedAt:       now,
		UpdatedAt:       now,
	}

	if pub.PublicationType != "round_fixtures" {
		t.Errorf("unexpected publication type: %s", pub.PublicationType)
	}
	if pub.ChannelID != -1001234567890 {
		t.Errorf("unexpected channel ID: %d", pub.ChannelID)
	}
}

func TestSelectBestStreakCandidate_MultiLeagueAndContinuation(t *testing.T) {
	now := time.Now()
	f1 := int64(1001)
	f2 := int64(1055)
	fSerieA := int64(2001)

	// 1. Случай: команда 10 уже выходила на матче f1 (новых матчей нет) -> должна быть пропущена
	candidatesSameMatch := []analytics.StreakRecord{
		{
			LeagueID:      8,
			EntityID:      10,
			EntityName:    "Арсенал",
			StreakType:    analytics.StreakTypeTeamWin,
			Scope:         analytics.StreakScopeLeague,
			Length:        6,
			EndFixtureID:  &f1,
			EndDate:       now,
			InterestScore: 30.0,
		},
	}
	history := []publisher.PublishedFactHistoryItem{
		{LeagueID: 8, EntityID: 10, StreakType: analytics.StreakTypeTeamWin, Length: 6, EndFixtureID: f1},
	}
	if _, ok := publisher.SelectBestStreakCandidate(candidatesSameMatch, history, true); ok {
		t.Fatalf("expected already-published same EndFixtureID streak to be skipped")
	}

	// 2. Случай: Арсенал продлил серию с 6 до 7 побед (новый матч f2), НО в Серии А есть свежая серия Наполи (6 побед)
	// -> вперёд должна пройти свежая серия Наполи!
	candidatesWithFresh := []analytics.StreakRecord{
		{
			LeagueID:      8,
			EntityID:      10,
			EntityName:    "Арсенал",
			StreakType:    analytics.StreakTypeTeamWin,
			Scope:         analytics.StreakScopeLeague,
			Length:        7,
			EndFixtureID:  &f2,
			EndDate:       now,
			InterestScore: 25.2,
		},
		{
			LeagueID:      384,
			EntityID:      50,
			EntityName:    "Наполи",
			StreakType:    analytics.StreakTypeTeamWin,
			Scope:         analytics.StreakScopeLeague,
			Length:        6,
			EndFixtureID:  &fSerieA,
			EndDate:       now,
			InterestScore: 21.6,
		},
	}
	best, ok := publisher.SelectBestStreakCandidate(candidatesWithFresh, history, true)
	if !ok || best.EntityID != 50 {
		t.Fatalf("expected fresh Serie A streak (entity 50) to beat continuation, got %+v", best)
	}

	// 3. Случай: свежая серия Наполи тоже уже вышла -> теперь продолжение серии Арсенала (7 побед, f2) выходит в эфир!
	historyBoth := append(history, publisher.PublishedFactHistoryItem{
		LeagueID: 384, EntityID: 50, StreakType: analytics.StreakTypeTeamWin, Length: 6, EndFixtureID: fSerieA,
	})
	bestCont, ok := publisher.SelectBestStreakCandidate(candidatesWithFresh, historyBoth, true)
	if !ok || bestCont.EntityID != 10 || bestCont.Length != 7 {
		t.Fatalf("expected extended 7-win streak (entity 10) to be selected when no fresh streak remains, got %+v", bestCont)
	}

	// 4. Случай: 7-дневный кулдаун на клуб — Барселона (entity 83, гигантский InterestScore 98.0) выходила 2 дня назад,
	// сыграла новый матч fBarcaNew, но вперёд обязан выйти другой клуб из другой лиги (Наполи, score 21.6)!
	fBarcaOld := int64(3001)
	fBarcaNew := int64(3055)
	candidatesCooldown := []analytics.StreakRecord{
		{
			LeagueID:      564,
			EntityID:      83,
			EntityName:    "Барселона",
			StreakType:    analytics.StreakTypeTeamScoring,
			Scope:         analytics.StreakScopeHome,
			Length:        46,
			EndFixtureID:  &fBarcaNew,
			EndDate:       now,
			InterestScore: 98.0,
		},
		{
			LeagueID:      384,
			EntityID:      50,
			EntityName:    "Наполи",
			StreakType:    analytics.StreakTypeTeamWin,
			Scope:         analytics.StreakScopeLeague,
			Length:        6,
			EndFixtureID:  &fSerieA,
			EndDate:       now,
			InterestScore: 21.6,
		},
	}
	historyRecentBarca := []publisher.PublishedFactHistoryItem{
		{
			LeagueID:     564,
			EntityID:     83,
			StreakType:   analytics.StreakTypeTeamScoring,
			Length:       58,
			EndFixtureID: fBarcaOld,
			PublishedAt:  now.Add(-48 * time.Hour),
		},
	}
	bestAfterCooldown, ok := publisher.SelectBestStreakCandidate(candidatesCooldown, historyRecentBarca, true)
	if !ok || bestAfterCooldown.EntityID != 50 {
		t.Fatalf("expected 7-day cooldown to defer Barcelona (entity 83) in favor of fresh club (entity 50), got %+v", bestAfterCooldown)
	}
}
