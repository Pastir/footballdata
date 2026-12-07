package press

import (
	"testing"

	"github.com/Pastir/footballdata/config"
)

func TestBuildLLMCandidates_PrioritizesCheapLiteModels(t *testing.T) {
	cfg := &config.LLMConf{
		ActiveProvider: "gemini",
		Providers: map[string]config.LLMProviderConf{
			"gemini": {
				BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai",
				APIKey:  "test-key",
				Model:   "gemini-3.5-flash",
			},
		},
	}

	cands := buildLLMCandidates(cfg)
	if len(cands) < 4 {
		t.Fatalf("expected at least 4 candidates, got %d", len(cands))
	}
	if cands[0].Model != "gemini-3.5-flash-lite" {
		t.Errorf("expected gemini-3.5-flash-lite first, got %s", cands[0].Model)
	}
	if cands[len(cands)-1].Model != "gemini-3.5-flash" {
		t.Errorf("expected gemini-3.5-flash last, got %s", cands[len(cands)-1].Model)
	}
}

func TestIsCompletePressSummary(t *testing.T) {
	truncated := "🔥 <b>ДИКИЙ ТРИЛЛЕР В МАДРИДЕ</b>\n\nЛа Лига давно не видела ничего подобного: «Бетис» в гостях вырвал победу у «Атлетико» со счетом 6:5 в одном из сам"
	if isCompletePressSummary(truncated) {
		t.Errorf("expected truncated summary to be rejected")
	}

	complete := "🔥 <b>ДИКИЙ ТРИЛЛЕР В МАДРИДЕ: 11 ГОЛОВ!</b>\n\nЛа Лига давно не видела ничего подобного: «Бетис» в гостях вырвал победу у «Атлетико» в безумной перестрелке, где оборона обеих команд взяла выходной.\n\n<i>Как вам такой открытый футбол без центра поля?</i>"
	if !isCompletePressSummary(complete) {
		t.Errorf("expected complete summary to pass validation")
	}
}
