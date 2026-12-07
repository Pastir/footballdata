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
	"unicode"
	"unicode/utf8"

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
		httpClient: &http.Client{Timeout: 35 * time.Second},
	}
}

type llmCandidate struct {
	Name    string
	Model   string
	BaseURL string
	APIKey  string
}

var cheapGeminiLiteModels = []string{
	"gemini-3.5-flash-lite",
	"gemini-3.1-flash-lite",
	"gemini-flash-lite-latest",
}

func isGeminiProvider(name string, p config.LLMProviderConf) bool {
	return name == "gemini" || strings.Contains(strings.ToLower(p.BaseURL), "generativelanguage.googleapis.com")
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

	type namedProvider struct {
		name string
		conf config.LLMProviderConf
	}
	var deferredHeavyGemini []namedProvider

	for _, name := range order {
		p, ok := llmCfg.Providers[name]
		if !ok || p.APIKey == "" || p.BaseURL == "" {
			continue
		}
		if isGeminiProvider(name, p) {
			// В первую очередь используем дешёвые и быстрые flash-lite модели
			if strings.Contains(strings.ToLower(p.Model), "lite") {
				addCandidate(name, p)
			} else if p.Model != "" {
				deferredHeavyGemini = append(deferredHeavyGemini, namedProvider{name: name, conf: p})
			}
			for _, fallbackModel := range cheapGeminiLiteModels {
				alt := p
				alt.Model = fallbackModel
				addCandidate("gemini:"+fallbackModel, alt)
			}
			continue
		}
		addCandidate(name, p)
	}

	// Подхватываем оставшиеся провайдеры
	for name, p := range llmCfg.Providers {
		if isGeminiProvider(name, p) && !strings.Contains(strings.ToLower(p.Model), "lite") {
			deferredHeavyGemini = append(deferredHeavyGemini, namedProvider{name: name, conf: p})
			for _, fallbackModel := range cheapGeminiLiteModels {
				alt := p
				alt.Model = fallbackModel
				addCandidate("gemini:"+fallbackModel, alt)
			}
			continue
		}
		addCandidate(name, p)
	}

	for _, hp := range deferredHeavyGemini {
		addCandidate(hp.name, hp.conf)
	}

	return list
}

func isCompletePressSummary(s string) bool {
	if utf8.RuneCountInString(s) < 200 {
		return false
	}
	if strings.Count(s, "<b>") != strings.Count(s, "</b>") ||
		strings.Count(s, "<i>") != strings.Count(s, "</i>") ||
		strings.Count(s, "<") != strings.Count(s, ">") {
		return false
	}
	tail := strings.TrimSpace(s)
	for {
		trimmed := strings.TrimSuffix(strings.TrimSuffix(tail, "</b>"), "</i>")
		trimmed = strings.TrimSpace(trimmed)
		if trimmed == tail {
			break
		}
		tail = trimmed
	}
	if tail == "" {
		return false
	}
	lastRune, _ := utf8.DecodeLastRuneInString(tail)
	if unicode.IsLetter(lastRune) || unicode.IsDigit(lastRune) || lastRune == ',' || lastRune == ':' || lastRune == ';' || lastRune == '-' || lastRune == '«' {
		return false
	}
	return true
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
		Message      openAIChatMessage `json:"message"`
		FinishReason string            `json:"finish_reason"`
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
	for _, cand := range candidates {
		maxAttempts := 1

		reqPayload := openAIChatRequest{
			Model: cand.Model,
			Messages: []openAIChatMessage{
				{Role: "system", Content: systemPrompt},
				{Role: "user", Content: userContent},
			},
			Temperature: 0.65,
			MaxTokens:   4096,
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
					choice := chatResp.Choices[0]
					if strings.EqualFold(choice.FinishReason, "length") || strings.EqualFold(choice.FinishReason, "max_tokens") {
						errs = append(errs, fmt.Sprintf("%s: truncated by finish_reason=%s", cand.Name, choice.FinishReason))
						break
					}
					text := sanitizeTelegramLLMHTML(choice.Message.Content)
					if isCompletePressSummary(text) {
						return text, nil
					}
					errs = append(errs, fmt.Sprintf("%s: incomplete or truncated summary", cand.Name))
					break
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
