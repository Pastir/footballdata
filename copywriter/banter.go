package copywriter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/Pastir/footballdata/analytics"
	"github.com/Pastir/footballdata/config"
)

// GenerateBanterPostHTML формирует живой текст поста с карточкой аномалии:
// при наличии настроенного бесплатного LLM-провайдера (Gemini в config.Config.LLM) генерирует авторский текст
// по точным фактам матча, а при недоступности LLM возвращает детерминированный шаблон.
func GenerateBanterPostHTML(a analytics.MatchAnomaly, matchesURL string, tableURL ...string) string {
	if matchesURL == "" {
		matchesURL = "https://t.me/football_data_lab_bot/data_lab"
	}
	if !strings.HasPrefix(matchesURL, "http://") && !strings.HasPrefix(matchesURL, "https://") {
		matchesURL = "https://" + matchesURL
	}

	footer := fmt.Sprintf(`<a href="%s">Все матчи</a>`, matchesURL)
	if len(tableURL) > 0 && tableURL[0] != "" {
		tURL := tableURL[0]
		if !strings.HasPrefix(tURL, "http://") && !strings.HasPrefix(tURL, "https://") {
			tURL = "https://" + tURL
		}
		footer = fmt.Sprintf(`<a href="%s">Все матчи</a> · <a href="%s">Турнирная таблица</a>`, matchesURL, tURL)
	}

	if llmText, err := generateBanterViaLLM(context.Background(), config.Config.LLM, a, footer); err == nil && llmText != "" {
		return llmText
	}

	return generateBanterDeterministic(a, footer)
}

func buildBanterLLMCandidates(llmCfg *config.LLMConf) []config.LLMProviderConf {
	if llmCfg == nil || len(llmCfg.Providers) == 0 {
		return nil
	}
	seen := make(map[string]bool)
	var list []config.LLMProviderConf
	add := func(p config.LLMProviderConf) {
		if p.APIKey == "" || p.BaseURL == "" || p.Model == "" {
			return
		}
		key := strings.TrimRight(p.BaseURL, "/") + "|" + p.Model
		if seen[key] {
			return
		}
		seen[key] = true
		list = append(list, p)
	}

	order := []string{llmCfg.ActiveProvider}
	if order[0] == "" {
		order[0] = "gemini"
	}
	order = append(order, llmCfg.FallbackOrder...)

	var geminiBase *config.LLMProviderConf
	for _, name := range order {
		if p, ok := llmCfg.Providers[name]; ok {
			add(p)
			if geminiBase == nil && (name == "gemini" || strings.Contains(p.BaseURL, "generativelanguage.googleapis.com")) && p.APIKey != "" {
				cp := p
				geminiBase = &cp
			}
		}
	}
	if geminiBase != nil {
		for _, fm := range []string{"gemini-3.5-flash-lite", "gemini-3.1-flash-lite", "gemini-flash-lite-latest"} {
			cp := *geminiBase
			cp.Model = fm
			add(cp)
		}
	}
	for _, p := range llmCfg.Providers {
		add(p)
	}
	return list
}

func generateBanterViaLLM(ctx context.Context, llmCfg *config.LLMConf, a analytics.MatchAnomaly, footer string) (string, error) {
	candidates := buildBanterLLMCandidates(llmCfg)
	if len(candidates) == 0 {
		return "", fmt.Errorf("llm not configured")
	}

	hXG := 0.0
	if a.HomeXG != nil {
		hXG = *a.HomeXG
	}
	aXG := 0.0
	if a.AwayXG != nil {
		aXG = *a.AwayXG
	}

	timelineStr := "нет данных"
	if len(a.GoalTimeline) > 0 {
		timelineStr = strings.Join(a.GoalTimeline, "; ")
	}

	heroStr := ""
	if a.IsHeroPlayer && a.HeroName != "" {
		heroStr = fmt.Sprintf("\nГерой матча: %s (%s) — %s (%s)", a.HeroName, a.HeroTeam, a.HeroStatBig, a.HeroStatSmall)
	}

	systemPrompt := `Ты — главный аналитик и автор футбольного Telegram-канала Football Data Lab.
Напиши яркий, живой, остроумный пост на русском языке (с поддержкой только базовых HTML-тегов Telegram: <b> и <i>) по итогам главного статистического события тура.

Правила:
1. Первая строка — броский заголовок КАПСОМ в теге <b> с 1 эмодзи, отражающий суть события (камбэк, разгром, голевая перестрелка, автобус/ограбление по xG, хет-трик или подвиг вратаря).
2. Вторая строка (через пустую строку) — счёт матча: <b>Хозяева X : Y Гости</b>.
3. Далее 1–2 коротких динамичных абзаца с разбором драмы матча. Если в концовке (88'+ / 90+') было забито два или более голов (например, на 90+2' и 90+5'), ОБЯЗАТЕЛЬНО опиши оба гола и то, как вырвали победу или перевернули игру в добавленное время!
4. Затем компактный блок цифр со списком через «•»:
📊 <b>Анатомия матча:</b>
• xG: <b>... vs ...</b>
• Удары: <b>... vs ...</b>
• Владение: <b>...% vs ...%</b>
(и ключевой факт развязки или сейвов).
5. В конце задай 1 короткий вопрос подписчикам для обсуждения.
6. Строго используй ТОЛЬКО переданные цифры и минуты голов. Не выдумывай фамилии или рекорды. Не используй Markdown (** или #), только HTML <b> и <i>. Не добавляй ссылки внизу — они добавляются автоматически.`

	userPrompt := fmt.Sprintf(
		"Лига: %s (%s)\nКатегория события: %s (%s)\nМатч: %s %d : %d %s\nСводка: %s\nЦитата/Факт: %s\nХронология всех голов: %s%s\nСтатистика (Хозяева vs Гости):\n- xG: %.2f vs %.2f\n- Удары: %d vs %d\n- Владение: %d%% vs %d%%\n- Сейвы: %d vs %d",
		a.LeagueName, a.RoundName,
		a.BadgeText, a.TagText,
		a.TeamHomeName, a.ScoreHome, a.ScoreAway, a.TeamAwayName,
		a.AnomalySummary,
		a.FooterQuote,
		timelineStr,
		heroStr,
		hXG, aXG,
		a.HomeShots, a.AwayShots,
		a.HomePossession, a.AwayPossession,
		a.HomeSaves, a.AwaySaves,
	)

	client := &http.Client{Timeout: 30 * time.Second}
	for _, provider := range candidates {
		reqBody := chatRequest{
			Model: provider.Model,
			Messages: []chatMessage{
				{Role: "system", Content: systemPrompt},
				{Role: "user", Content: userPrompt},
			},
			Temperature: 0.65,
			MaxTokens:   1200,
		}

		bodyBytes, err := json.Marshal(reqBody)
		if err != nil {
			continue
		}

		baseURL := strings.TrimRight(provider.BaseURL, "/")
		endpoint := fmt.Sprintf("%s/chat/completions", baseURL)

		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
		if err != nil {
			continue
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Authorization", fmt.Sprintf("Bearer %s", provider.APIKey))

		resp, err := client.Do(httpReq)
		if err != nil {
			continue
		}

		respBytes, readErr := io.ReadAll(resp.Body)
		status := resp.StatusCode
		resp.Body.Close()

		if readErr != nil || status != http.StatusOK {
			continue
		}

		var chatResp chatResponse
		if err := json.Unmarshal(respBytes, &chatResp); err != nil || len(chatResp.Choices) == 0 {
			continue
		}

		content := strings.TrimSpace(chatResp.Choices[0].Message.Content)
		content = strings.ReplaceAll(content, "**", "")
		if content != "" {
			return fmt.Sprintf("%s\n\n%s", content, footer), nil
		}
	}

	return "", fmt.Errorf("all llm candidates failed")
}

func generateBanterDeterministic(a analytics.MatchAnomaly, footer string) string {

	hXG := 0.0
	if a.HomeXG != nil {
		hXG = *a.HomeXG
	}
	aXG := 0.0
	if a.AwayXG != nil {
		aXG = *a.AwayXG
	}

	switch a.Type {
	case analytics.AnomalyTypeXGRobbery:
		winner := a.TeamAwayName
		loser := a.TeamHomeName
		winnerXG := aXG
		if a.ScoreHome > a.ScoreAway {
			winner = a.TeamHomeName
			loser = a.TeamAwayName
			winnerXG = hXG
		}

		return fmt.Sprintf(
			`🚌 <b>ОГРАБЛЕНИЕ ТУРА: КПД 1000%%</b>

<b>%s %d : %d %s</b>

%s понадобилось всего <b>%.2f xG</b> и святой дух вратаря, чтобы наказать %s и увезти очки. Футбольная справедливость временно покинула стадион.

📊 <b>Анатомия матча:</b>
• xG: <b>%.2f vs %.2f</b>
• Удары: <b>%d vs %d</b>
• Владение: <b>%d%% vs %d%%</b>
• Сейвы: <b>%d vs %d</b>

%s`,
			a.TeamHomeName, a.ScoreHome, a.ScoreAway, a.TeamAwayName,
			winner, winnerXG, loser,
			hXG, aXG,
			a.HomeShots, a.AwayShots,
			a.HomePossession, a.AwayPossession,
			a.HomeSaves, a.AwaySaves,
			footer,
		)

	case analytics.AnomalyTypeLateDrama:
		if a.BadgeText == "Камбэк тура" {
			return fmt.Sprintf(
				`⚡ <b>СУПЕРКАМБЭК ТУРА: ВЫРВАЛИ ПОБЕДУ В КОНЦОВКЕ!</b>

<b>%s %d : %d %s</b>

%s

📊 <b>Анатомия камбэка:</b>
• xG: <b>%.2f vs %.2f</b>
• Удары: <b>%d vs %d</b>
• Владение: <b>%d%% vs %d%%</b>
• Развязка: <b>%s</b>

Никогда не уходите со стадиона и не выключайте трансляцию до финального свистка!

%s`,
				a.TeamHomeName, a.ScoreHome, a.ScoreAway, a.TeamAwayName,
				a.FooterQuote,
				hXG, aXG,
				a.HomeShots, a.AwayShots,
				a.HomePossession, a.AwayPossession,
				a.AnomalySummary,
				footer,
			)
		}

		if a.BadgeText == "Спасение 90+" {
			return fmt.Sprintf(
				`🧊 <b>СПАСЕНИЕ ТУРА: НИЧЬЯ НА ПОСЛЕДНИХ СЕКУНДАХ!</b>

<b>%s %d : %d %s</b>

%s

📊 <b>Анатомия драмы:</b>
• xG: <b>%.2f vs %.2f</b>
• Удары: <b>%d vs %d</b>
• Владение: <b>%d%% vs %d%%</b>
• Исход: <b>%s</b>

%s`,
				a.TeamHomeName, a.ScoreHome, a.ScoreAway, a.TeamAwayName,
				a.FooterQuote,
				hXG, aXG,
				a.HomeShots, a.AwayShots,
				a.HomePossession, a.AwayPossession,
				a.AnomalySummary,
				footer,
			)
		}

		return fmt.Sprintf(
			`⏱️ <b>ВАЛИДОЛ ТУРА: РАЗВЯЗКА В КОНЦОВКЕ!</b>

<b>%s %d : %d %s</b>

%s

📊 <b>Цифры триллера:</b>
• xG: <b>%.2f vs %.2f</b>
• Удары: <b>%d vs %d</b>
• Владение: <b>%d%% vs %d%%</b>
• Исход: <b>%s</b>

Никогда не выключайте трансляцию до свистка судьи! 

%s`,
			a.TeamHomeName, a.ScoreHome, a.ScoreAway, a.TeamAwayName,
			a.FooterQuote,
			hXG, aXG,
			a.HomeShots, a.AwayShots,
			a.HomePossession, a.AwayPossession,
			a.AnomalySummary,
			footer,
		)

	case analytics.AnomalyTypeSuperSub:
		return fmt.Sprintf(
			`🃏 <b>СУПЕР-ДЖОКЕР ТУРА: ВЫШЕЛ И РЕШИЛ</b>

<b>%s («%s»)</b>

Матч: <b>%s %d : %d %s</b>

Тренер бросил в бой свежие силы со скамейки — и игрок перевернул матч в одиночку: <b>%s</b>! Премия за идеальное чутье тренерского штаба.

%s`,
			a.HeroName, a.HeroTeam,
			a.TeamHomeName, a.ScoreHome, a.ScoreAway, a.TeamAwayName,
			a.HeroStatBig,
			footer,
		)

	case analytics.AnomalyTypeGoalkeeperWall:
		saves := a.HomeSaves
		keeperTeam := a.TeamHomeName
		if a.AwaySaves > a.HomeSaves {
			saves = a.AwaySaves
			keeperTeam = a.TeamAwayName
		}

		return fmt.Sprintf(
			`🐙 <b>ВРАТАРЬ-ОСЬМИНОГ: МАСТЕРКЛАСС ТУРА</b>

<b>%s %d : %d %s</b>

Настоящий бенефис голкипера: <b>%d сейвов</b> за 90 минут! Пока полевые игроки трещали под шквалом атак, страж ворот «%s» тащил буквально всё.

📊 <b>Давление на ворота:</b>
• Удары соперника: <b>%d</b>
• Сейвы: <b>%d</b>
• Спасено от xG: <b>%.2f</b>

%s`,
			a.TeamHomeName, a.ScoreHome, a.ScoreAway, a.TeamAwayName,
			saves, keeperTeam,
			a.HomeShots+a.AwayShots-saves,
			saves,
			math.Max(hXG, aXG),
			footer,
		)

	case analytics.AnomalyTypeBlowout:
		return fmt.Sprintf(
			`💥 <b>МЕГА-РАЗГРОМ ТУРА: КАТОК БЕЗ ТОРМОЗОВ</b>

<b>%s %d : %d %s</b>

%s

📊 <b>Анатомия разгрома:</b>
• xG: <b>%.2f vs %.2f</b>
• Удары: <b>%d vs %d</b>
• Владение: <b>%d%% vs %d%%</b>
• Итог: <b>%s</b>

%s`,
			a.TeamHomeName, a.ScoreHome, a.ScoreAway, a.TeamAwayName,
			a.FooterQuote,
			hXG, aXG,
			a.HomeShots, a.AwayShots,
			a.HomePossession, a.AwayPossession,
			a.AnomalySummary,
			footer,
		)

	case analytics.AnomalyTypeGoalFest:
		return fmt.Sprintf(
			`🎢 <b>ПЕРЕСТРЕЛКА ТУРА: ОТКРЫТЫЙ ФУТБОЛ БЕЗ ЦЕНТРА ПОЛЯ!</b>

<b>%s %d : %d %s</b>

%s

📊 <b>Цифры голевого безумия:</b>
• xG: <b>%.2f vs %.2f</b>
• Удары: <b>%d vs %d</b>
• Владение: <b>%d%% vs %d%%</b>
• Результативность: <b>%s</b>

%s`,
			a.TeamHomeName, a.ScoreHome, a.ScoreAway, a.TeamAwayName,
			a.FooterQuote,
			hXG, aXG,
			a.HomeShots, a.AwayShots,
			a.HomePossession, a.AwayPossession,
			a.AnomalySummary,
			footer,
		)

	case analytics.AnomalyTypeEfficiencyHero:
		return fmt.Sprintf(
			`👑 <b>БЕНЕФИС ТУРА: %s</b>

<b>%s («%s»)</b>

Матч: <b>%s %d : %d %s</b>

%s

📊 <b>Статистика матча:</b>
• xG команд: <b>%.2f vs %.2f</b>
• Удары: <b>%d vs %d</b>
• Герой: <b>%s (%s)</b>

%s`,
			a.HeroStatBig,
			a.HeroName, a.HeroTeam,
			a.TeamHomeName, a.ScoreHome, a.ScoreAway, a.TeamAwayName,
			a.FooterQuote,
			hXG, aXG,
			a.HomeShots, a.AwayShots,
			a.HeroName, a.HeroStatSmall,
			footer,
		)

	case analytics.AnomalyTypeRedCardWin:
		return fmt.Sprintf(
			`🟥 <b>ПОДВИГ ТУРА: ПОБЕДА В МЕНЬШИНСТВЕ!</b>

<b>%s %d : %d %s</b>

%s

📊 <b>Цифры характера:</b>
• xG: <b>%.2f vs %.2f</b>
• Удары: <b>%d vs %d</b>
• Владение: <b>%d%% vs %d%%</b>
• Сюжет: <b>%s</b>

%s`,
			a.TeamHomeName, a.ScoreHome, a.ScoreAway, a.TeamAwayName,
			a.FooterQuote,
			hXG, aXG,
			a.HomeShots, a.AwayShots,
			a.HomePossession, a.AwayPossession,
			a.AnomalySummary,
			footer,
		)

	default:
		return fmt.Sprintf(
			`🔥 <b>СОБЫТИЕ ТУРА: %s</b>

<b>%s %d : %d %s</b>

%s

%s`,
			strings.ToUpper(a.BadgeText),
			a.TeamHomeName, a.ScoreHome, a.ScoreAway, a.TeamAwayName,
			a.FooterQuote,
			footer,
		)
	}
}
