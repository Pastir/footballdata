package copywriter

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Pastir/footballdata/analytics"
	"github.com/Pastir/footballdata/config"
)

func TestBuildBanterLLMCandidates_PrioritizesCheapLiteModels(t *testing.T) {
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

	cands := buildBanterLLMCandidates(cfg)
	if len(cands) < 4 {
		t.Fatalf("expected at least 4 candidates, got %d", len(cands))
	}
	if cands[0].Model != "gemini-3.5-flash-lite" {
		t.Errorf("expected cheapest model gemini-3.5-flash-lite first, got %s", cands[0].Model)
	}
	if cands[1].Model != "gemini-3.1-flash-lite" {
		t.Errorf("expected gemini-3.1-flash-lite second, got %s", cands[1].Model)
	}
	if cands[len(cands)-1].Model != "gemini-3.5-flash" {
		t.Errorf("expected heavy gemini-3.5-flash demoted to last fallback, got %s", cands[len(cands)-1].Model)
	}
}

func TestCleanAndValidateBanterLLMText_RejectsTruncatedOutputs(t *testing.T) {
	truncatedCases := []string{
		"<b>ОГРАБЛЕНИЕ ПО-ФРАНЦУЗСКИ 🐙</b>\n\n<b>Париж 0 : 0 Ле-Ман</b>\n\nПарижане владели мячом 7",
		"<b>НЕВЕРОЯТНЫЙ КАМБЭК В ЛЕВЕРКУЗЕНЕ! ⚡</b>\n\n<b>Байер 3 : 1 Гладбах</b>\n\n«Байер» снова устро",
		"<b>ВРАТАРСКИЙ ПЕРФОРМАНС ГОДА 🐙</b>\n\n<b>Борнмут 0 : 2 Халл Сити</b>\n\n«Борнмут» вла",
		// Длинный текст, но всё равно оборванный на полуслове:
		"<b>ОГРАБЛЕНИЕ ПО-ФРАНЦУЗСКИ 🐙</b>\n\n<b>Париж 0 : 0 Ле-Ман</b>\n\nПарижане весь вечер штурмовали штрафную соперника, нанесли больше двадцати ударов и наиграли на два верных гола, но голкипер гостей поймал кураж и тащил мёртвые мячи с ленточки на глазах у ошеломлённых трибун стадио",
	}

	for _, tc := range truncatedCases {
		if got, ok := cleanAndValidateBanterLLMText(tc, 850); ok {
			t.Errorf("expected truncated text to be rejected, but accepted: %q", got)
		}
	}

	validPost := `<b>ОГРАБЛЕНИЕ ПО-ФРАНЦУЗСКИ 🐙</b>

<b>Париж 0 : 0 Ле-Ман</b>

Хозяева заперли гостей в штрафной на все 90 минут и создали россыпь убойных моментов, но голкипер «Ле-Мана» выдал матч жизни и забрал сухарь вопреки всей футбольной логике.

📊 <b>Анатомия матча:</b>
• xG: <b>2.34 vs 0.21</b>
• Удары: <b>22 vs 3</b>
• Владение: <b>72% vs 28%</b>
• Сейвы: <b>1 vs 8</b>

<i>Чья оборона в этом туре впечатлила вас сильнее всего?</i>`

	got, ok := cleanAndValidateBanterLLMText(validPost, 850)
	if !ok || !strings.Contains(got, "Анатомия матча") {
		t.Fatalf("expected valid complete post to pass validation, ok=%v, got=%q", ok, got)
	}
}

func TestGenerateBanterViaLLM_SkipsLengthTruncatedResponse(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		if calls == 1 {
			// Имитация ответа, обрезанного по finish_reason = "length"
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"choices": []map[string]interface{}{
					{
						"finish_reason": "length",
						"message": map[string]string{
							"role":    "assistant",
							"content": "<b>ОГРАБЛЕНИЕ ПО-ФРАНЦУЗСКИ 🐙</b>\n\n<b>Париж 0 : 0 Ле-Ман</b>\n\nПарижане владели мячом 7",
						},
					},
				},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"choices": []map[string]interface{}{
				{
					"finish_reason": "stop",
					"message": map[string]string{
						"role": "assistant",
						"content": `<b>ОГРАБЛЕНИЕ ПО-ФРАНЦУЗСКИ 🐙</b>

<b>Париж 0 : 0 Ле-Ман</b>

Парижане владели мячом 72% времени и нанесли 22 удара, но вратарь гостей сотворил восемь спасений и отстоял нули на табло.

📊 <b>Анатомия матча:</b>
• xG: <b>2.34 vs 0.21</b>
• Удары: <b>22 vs 3</b>
• Владение: <b>72% vs 28%</b>

<i>Справедлив ли такой исход или чистый фарт вратаря?</i>`,
					},
				},
			},
		})
	}))
	defer srv.Close()

	cfg := &config.LLMConf{
		ActiveProvider: "gemini",
		Providers: map[string]config.LLMProviderConf{
			"gemini": {
				BaseURL: srv.URL,
				APIKey:  "test-key",
				Model:   "gemini-3.5-flash",
			},
		},
	}

	hXG, aXG := 2.34, 0.21
	anomaly := analytics.MatchAnomaly{
		LeagueName:     "Ligue 1",
		RoundName:      "Тур 13",
		BadgeText:      "Стена тура",
		TeamHomeName:   "Париж",
		TeamAwayName:   "Ле-Ман",
		ScoreHome:      0,
		ScoreAway:      0,
		HomeXG:         &hXG,
		AwayXG:         &aXG,
		HomeShots:      22,
		AwayShots:      3,
		HomePossession: 72,
		AwayPossession: 28,
		HomeSaves:      1,
		AwaySaves:      8,
	}

	out, err := generateBanterViaLLM(context.Background(), cfg, anomaly, `<a href="https://t.me/test">Все матчи</a>`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if calls < 2 {
		t.Errorf("expected fallback to second model after finish_reason=length, calls=%d", calls)
	}
	if !strings.Contains(out, "Справедлив ли такой исход") {
		t.Errorf("expected complete text from second model, got:\n%s", out)
	}
}
