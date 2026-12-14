package analytics

import "testing"

func TestRankMatchesOfRound_MarqueeClashBonus(t *testing.T) {
	ctx := RoundContext{
		TeamCount:        20,
		TotalTeamMatches: 38,
		Standings: []Standing{
			{TeamID: 9, Position: 2, Points: 32},  // Man City
			{TeamID: 8, Position: 3, Points: 30},  // Liverpool
			{TeamID: 71, Position: 5, Points: 26}, // Leeds
			{TeamID: 18, Position: 7, Points: 24}, // Chelsea
		},
	}

	matches := []MatchCandidate{
		{
			FixtureID:    1001,
			TeamHomeID:   8,
			TeamAwayID:   71,
			TeamHomeName: "Liverpool",
			TeamAwayName: "Leeds United",
			PositionHome: 3,
			PositionAway: 5,
			PointsHome:   30,
			PointsAway:   26,
			PlayedHome:   14,
			PlayedAway:   14,
			FormHome:     []string{"W", "W", "D", "W", "W"},
			FormAway:     []string{"W", "W", "W", "D", "W"},
		},
		{
			FixtureID:    1002,
			TeamHomeID:   9,
			TeamAwayID:   18,
			TeamHomeName: "Manchester City",
			TeamAwayName: "Chelsea",
			PositionHome: 2,
			PositionAway: 7,
			PointsHome:   32,
			PointsAway:   24,
			PlayedHome:   14,
			PlayedAway:   14,
			FormHome:     []string{"W", "D", "W", "W", "W"},
			FormAway:     []string{"W", "D", "L", "W", "D"},
		},
	}

	ranked, err := RankMatchesOfRound(matches, ctx)
	if err != nil {
		t.Fatalf("RankMatchesOfRound error: %v", err)
	}
	if len(ranked) != 2 {
		t.Fatalf("expected 2 ranked matches, got %d", len(ranked))
	}
	if ranked[0].FixtureID != 1002 {
		t.Fatalf("expected Man City vs Chelsea (1002) to win Match of the Round, got %s vs %s (%.2f vs %.2f)",
			ranked[0].TeamHome, ranked[0].TeamAway, ranked[0].FinalScore, ranked[1].FinalScore)
	}
}
