package publisher

import (
	"strings"
	"testing"

	"github.com/Pastir/footballdata/prediction"
)

func TestBuildSettlementRichPayloadAndHTML(t *testing.T) {
	pred := prediction.Prediction{
		ID:          11,
		BetType:     prediction.BetTypeAccumulator,
		Title:       "Топ-чемпионаты Европы — Экспресс тура (кэф 4.20)",
		TotalOdds:   4.20,
		Status:      prediction.StatusWon,
		ProfitUnits: 3.20,
	}

	items := []SettledMatchDisplay{
		{
			FixtureID:      1001,
			CountryFlag:    "🏴󠁧󠁢󠁥󠁮󠁧󠁿",
			HomeName:       "Арсенал",
			AwayName:       "Эвертон",
			ActualScoreFT:  "2:0",
			SelectionShort: FormatSelectionShort(prediction.MarketKey1X2, "1"),
			Odds:           1.65,
			Status:         prediction.StatusWon,
		},
		{
			FixtureID:      1002,
			CountryFlag:    "🇪🇸",
			HomeName:       "Хетафе",
			AwayName:       "Барселона",
			ActualScoreFT:  "1:3",
			SelectionShort: FormatSelectionShort(prediction.MarketKey1X2, "2"),
			Odds:           1.55,
			Status:         prediction.StatusWon,
		},
		{
			FixtureID:      1003,
			CountryFlag:    "🇩🇪",
			HomeName:       "Бавария",
			AwayName:       "Хайденхайм",
			ActualScoreFT:  "3:1",
			SelectionShort: FormatSelectionShort(prediction.MarketKeyOverUnder, "Over 2.5"),
			Odds:           1.64,
			Status:         prediction.StatusWon,
		},
	}

	rich := BuildSettlementRichPayload(pred, items)
	if len(rich.Blocks) != 4 {
		t.Fatalf("expected 4 rich blocks (2 headings + 2 tables), got %d", len(rich.Blocks))
	}
	if !strings.Contains(rich.Blocks[0].Text, "4.20") || !strings.Contains(rich.Blocks[0].Text, "ПРОГНОЗ ЗАШЁЛ") {
		t.Errorf("unexpected main heading: %s", rich.Blocks[0].Text)
	}
	if !strings.Contains(rich.Blocks[1].Text, "3 ИЗ 3") {
		t.Errorf("unexpected subheading: %s", rich.Blocks[1].Text)
	}
	if len(rich.Blocks[2].Cells) != 4 { // header + 3 legs
		t.Errorf("expected 4 table rows in match table, got %d", len(rich.Blocks[2].Cells))
	}
	if rich.Blocks[2].Cells[3][2].Text != "ТБ 2.5 · 1.64" {
		t.Errorf("expected 'ТБ 2.5 · 1.64', got %q", rich.Blocks[2].Cells[3][2].Text)
	}

	htmlOut := BuildSettlementHTMLText(pred, items, "https://t.me/football_data_lab_bot/data_lab?startapp=all_matches")
	for _, mustHave := range []string{"4.20", "Арсенал — Эвертон", "2:0", "1.65", "+3.20 u", "ТБ 2.5"} {
		if !strings.Contains(htmlOut, mustHave) {
			t.Errorf("expected HTML output to contain %q, got:\n%s", mustHave, htmlOut)
		}
	}

	// Проверяем корректное отображение незашедшего купона (2 из 3)
	pred.Status = prediction.StatusLost
	pred.ProfitUnits = -1.00
	items[1].Status = prediction.StatusLost
	items[1].ActualScoreFT = "1:1"

	lostRich := BuildSettlementRichPayload(pred, items)
	if !strings.Contains(lostRich.Blocks[0].Text, "КЭФ ПРОГНОЗА 4.20") {
		t.Errorf("expected odds in lost heading, got %s", lostRich.Blocks[0].Text)
	}
	if !strings.Contains(lostRich.Blocks[1].Text, "2 ИЗ 3") {
		t.Errorf("expected 2 ИЗ 3 in subheading, got %s", lostRich.Blocks[1].Text)
	}
}
