package press

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Pastir/footballdata/config"
)

// Summarizer выполняет генерацию русскоязычной выжимки через LLM (Gemini, DeepSeek, OpenAI)
type Summarizer struct {
	llmCfg     *config.LLMConf
	httpClient *http.Client
}

// NewSummarizer инициализирует суммаризатор на базе активной конфигурации
func NewSummarizer(llmCfg *config.LLMConf) *Summarizer {
	return &Summarizer{
		llmCfg:     llmCfg,
		httpClient: &http.Client{Timeout: 22 * time.Second},
	}
}

type llmCandidate struct {
	Name    string
	Model   string
	BaseURL string
	APIKey  string
}

func buildLLMCandidates(llmCfg *config.LLMConf) []llmCandidate {
	if llmCfg == nil || len(llmCfg.Providers) == 0 {
		return nil
	}

	seen := make(map[string]bool)
	var list []llmCandidate

	addCandidate := func(name string, p config.LLMProviderConf) {
		if p.APIKey == "" || p.BaseURL == "" || p.Model == "" {
			return
		}
		key := strings.TrimRight(p.BaseURL, "/") + "|" + p.Model
		if seen[key] {
			return
		}
		seen[key] = true
		list = append(list, llmCandidate{
			Name:    name,
			Model:   p.Model,
			BaseURL: strings.TrimRight(p.BaseURL, "/"),
			APIKey:  p.APIKey,
		})
	}

	order := make([]string, 0, len(llmCfg.FallbackOrder)+2)
	if llmCfg.ActiveProvider != "" {
		order = append(order, llmCfg.ActiveProvider)
	} else {
		order = append(order, "gemini")
	}
	order = append(order, llmCfg.FallbackOrder...)

	var geminiTemplate *config.LLMProviderConf
	for _, name := range order {
		if p, ok := llmCfg.Providers[name]; ok {
			addCandidate(name, p)
			if geminiTemplate == nil && (name == "gemini" || strings.Contains(p.BaseURL, "generativelanguage.googleapis.com")) && p.APIKey != "" {
				cp := p
				geminiTemplate = &cp
			}
		}
	}

	// Автоматический каскад лёгких резервных моделей Gemini на том же бесплатном ключе
	// (защита от 503 UNAVAILABLE и таймаутов основной модели в часы пик).
	if geminiTemplate != nil {
		for _, fallbackModel := range []string{"gemini-2.5-flash-lite", "gemini-2.0-flash"} {
			alt := *geminiTemplate
			alt.Model = fallbackModel
			addCandidate("gemini:"+fallbackModel, alt)
		}
	}

	// Подхватываем любые оставшиеся настроенные провайдеры из карты Providers
	for name, p := range llmCfg.Providers {
		addCandidate(name, p)
	}

	return list
}

var markdownBoldRe = strings.NewReplacer("**", "")

func sanitizeTelegramLLMHTML(s string) string {
	s = strings.TrimSpace(s)
	// Если модель случайно обернула ответ в ```html ... ```
	s = strings.TrimPrefix(s, "```html")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	s = markdownBoldRe.Replace(s)
	return strings.TrimSpace(s)
}

type openAIChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type openAIChatRequest struct {
	Model       string              `json:"model"`
	Messages    []openAIChatMessage `json:"messages"`
	Temperature float64             `json:"temperature"`
	MaxTokens   int                 `json:"max_tokens"`
}

type openAIChatResponse struct {
	Choices []struct {
		Message openAIChatMessage `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// GenerateSummary формирует сочный интригующий пост на русском языке для Telegram с поддержкой каскада моделей (Fallback)
func (s *Summarizer) GenerateSummary(ctx context.Context, a Article) (string, error) {
	candidates := buildLLMCandidates(s.llmCfg)
	if len(candidates) == 0 {
		return "", fmt.Errorf("no valid llm providers configured")
	}

	systemPrompt := `Ты — главный спортивный редактор и футбольный аналитик Telegram-канала Football Data Lab.
Твоя задача — перевести и превратить зарубежную футбольную новость (с английского, испанского, итальянского, немецкого или французского языка) в сочный, живой, аналитический пост для русскоязычной аудитории.

Правила оформления:
1. Заголовок: Броский заголовок в теге <b>...</b> с 1-2 тематическими эмодзи (например: 🚨 <b>ИНСАЙД</b>, 🔥 <b>ТРАНСФЕРНАЯ БОМБА</b>, ⚡️ <b>ОФИЦИАЛЬНО</b>, 🧠 <b>ТАКТИКА И ЦИФРЫ</b>).
2. Тело поста: 2-3 коротких абзаца без воды и канцелярита: суть события, почему это важно для клуба/игрока/тренера, турнирные или финансовые последствия.
3. Стиль: Уверенный, экспертный, слегка ироничный тон (уровень The Athletic).
4. Завершение: Короткий вопрос к подписчикам в теге <i>...</i> для обсуждения в комментариях.
5. Форматирование: Используй ТОЛЬКО HTML-теги Telegram <b> и <i>. НЕ используй Markdown (** или #). Не выдумывай факты, которых нет в источнике, и не ставь хэштеги.`

	userContent := fmt.Sprintf(
		"Источник: %s\nЗаголовок: %s\nКраткое содержание: %s",
		a.Source,
		a.OriginalTitle,
		a.OriginalLead,
	)

	var errs []string
	for idx, cand := range candidates {
		maxAttempts := 1
		if idx == 0 {
			maxAttempts = 2 // На основной модели делаем 1 повтор при временном 503/таймауте, затем сразу переключаемся на резервную
		}

		reqPayload := openAIChatRequest{
			Model: cand.Model,
			Messages: []openAIChatMessage{
				{Role: "system", Content: systemPrompt},
				{Role: "user", Content: userContent},
			},
			Temperature: 0.65,
			MaxTokens:   1800,
		}

		bodyBytes, err := json.Marshal(reqPayload)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: marshal: %v", cand.Name, err))
			continue
		}

		endpoint := fmt.Sprintf("%s/chat/completions", cand.BaseURL)

		for attempt := 1; attempt <= maxAttempts; attempt++ {
			httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
			if err != nil {
				errs = append(errs, fmt.Sprintf("%s: build req: %v", cand.Name, err))
				break
			}

			httpReq.Header.Set("Content-Type", "application/json")
			httpReq.Header.Set("Authorization", fmt.Sprintf("Bearer %s", cand.APIKey))

			resp, err := s.httpClient.Do(httpReq)
			if err != nil {
				errs = append(errs, fmt.Sprintf("%s (attempt %d): %v", cand.Name, attempt, err))
				if attempt < maxAttempts {
					time.Sleep(4 * time.Second)
					continue
				}
				break
			}

			respBytes, readErr := io.ReadAll(resp.Body)
			status := resp.StatusCode
			resp.Body.Close()

			if readErr != nil {
				errs = append(errs, fmt.Sprintf("%s: read body: %v", cand.Name, readErr))
				break
			}

			if status == http.StatusOK {
				var chatResp openAIChatResponse
				if uErr := json.Unmarshal(respBytes, &chatResp); uErr == nil && len(chatResp.Choices) > 0 {
					text := sanitizeTelegramLLMHTML(chatResp.Choices[0].Message.Content)
					if text != "" {
						return text, nil
					}
				}
				errs = append(errs, fmt.Sprintf("%s: empty choices", cand.Name))
				break
			}

			if (status == http.StatusServiceUnavailable || status == http.StatusTooManyRequests) && attempt < maxAttempts {
				time.Sleep(5 * time.Second)
				continue
			}

			errs = append(errs, fmt.Sprintf("%s: status %d", cand.Name, status))
			break
		}
	}

	return "", fmt.Errorf("all llm candidates failed (%s)", strings.Join(errs, "; "))
}
