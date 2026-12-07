package publisher

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Pastir/footballdata/analytics"
	"github.com/Pastir/footballdata/config"
	"github.com/Pastir/footballdata/copywriter"
	"github.com/Pastir/footballdata/db"
	"github.com/Pastir/footballdata/renderer"
	"github.com/Pastir/footballdata/viewmodel"
	"go.uber.org/zap"
)

func buildMiniAppDeepLink(baseURL string, leagueID, roundID int, fixtureID int64) string {
	botUser := "football_data_lab_bot"
	shortName := "data_lab"
	if config.Config.WebApp != nil {
		if config.Config.WebApp.BotUsername != "" {
			botUser = config.Config.WebApp.BotUsername
		}
		if config.Config.WebApp.BotShortName != "" {
			shortName = config.Config.WebApp.BotShortName
		}
	}
	if leagueID > 0 {
		return fmt.Sprintf("https://t.me/%s/%s?startapp=%d", botUser, shortName, leagueID)
	}
	return fmt.Sprintf("https://t.me/%s/%s", botUser, shortName)
}

// dispatchBanter обнаруживает аномалии/драму тура и генерирует инфографическую карточку 1200x1200px с постом
func dispatchBanter(ctx context.Context, taskData config.TaskData, log *zap.Logger) error {
	pool := db.DBx.PGxPool
	if pool == nil {
		return fmt.Errorf("database connection pool is not initialized")
	}

	leagueID := taskData.GetLeagueId()
	if leagueID == 0 {
		leagueID = 8 // По умолчанию АПЛ
	}
	roundID := taskData.GetRoundId()

	log.Info("scanning round for anomalies and banter events", zap.Int("leagueId", leagueID), zap.Int("roundId", roundID))
	anomalies, err := analytics.FindRoundAnomalies(ctx, pool, leagueID, roundID)
	if err != nil {
		return fmt.Errorf("find round anomalies: %w", err)
	}

	if len(anomalies) == 0 {
		fmt.Printf("ℹ️ В лиге %d (тур %d) не зафиксировано явных аномалий или драмы.\n", leagueID, roundID)
		return nil
	}

	bestAnomaly := anomalies[0]
	fmt.Printf("🎯 Найдена главная аномалия тура: %s (%s, Score: %.1f)\n",
		bestAnomaly.BadgeText, bestAnomaly.AnomalySummary, bestAnomaly.SeverityScore)

	vm := viewmodel.BuildBanterCardViewModel(bestAnomaly)

	templatePath := filepath.Join("template", "banter_card_template.html")
	if _, err := os.Stat(templatePath); os.IsNotExist(err) {
		templatePath = filepath.Join("..", "template", "banter_card_template.html")
	}

	outputPath := taskData.GetOutput()
	if outputPath == "" {
		outputPath = fmt.Sprintf("banter_%d_%d.png", bestAnomaly.LeagueID, bestAnomaly.FixtureID)
	}

	botUser := "football_data_lab_bot"
	shortName := "data_lab"
	if config.Config.WebApp != nil {
		if config.Config.WebApp.BotUsername != "" {
			botUser = strings.TrimPrefix(config.Config.WebApp.BotUsername, "@")
		}
		if config.Config.WebApp.BotShortName != "" {
			shortName = config.Config.WebApp.BotShortName
		}
	}

	matchesURL := fmt.Sprintf("https://t.me/%s/%s?startapp=%d_matches", botUser, shortName, bestAnomaly.LeagueID)
	tableURL := fmt.Sprintf("https://t.me/%s/%s?startapp=%d_table", botUser, shortName, bestAnomaly.LeagueID)

	postHTML := copywriter.GenerateBanterPostHTML(bestAnomaly, matchesURL, tableURL)

	if !taskData.GetPublish() {
		fmt.Println("==================================================")
		fmt.Printf("[DRY-RUN] КАРТОЧКА АНОМАЛИИ (%s):\n", bestAnomaly.BadgeText)
		fmt.Println("--------------------------------------------------")
		fmt.Println(postHTML)
		fmt.Printf("Файл постера: %s (Шаблон: %s)\n", outputPath, templatePath)
		fmt.Println("==================================================")
		return nil
	}

	// Рендерим постер 1200x1200px через Chromium
	fmt.Printf("🎨 Рендеринг постера аномалии в %s...\n", outputPath)
	if err := renderer.RenderBanterCardPNG(vm, templatePath, outputPath); err != nil {
		return fmt.Errorf("render banter card png: %w", err)
	}

	tg := config.Config.TG
	if tg == nil || tg.BotToken == "" || tg.ChannelID == "" {
		return fmt.Errorf("telegram configuration missing")
	}

	// Вариант А: отправка без инлайн-кнопок для включения нативного треда комментариев Telegram
	fmt.Printf("🚀 Отправка карточки аномалии в Telegram (%s)...\n", tg.ChannelID)
	msgID, err := SendPhotoWithResult(ctx, tg.BotToken, tg.ChannelID, postHTML, outputPath)
	if err != nil {
		return fmt.Errorf("send banter photo to telegram: %w", err)
	}

	channelIDInt, _ := strconv.ParseInt(tg.ChannelID, 10, 64)
	storage := getStorage(ctx)
	if storage != nil {
		lID := bestAnomaly.LeagueID
		rID := bestAnomaly.RoundID
		pub := &Publication{
			ChannelID:       channelIDInt,
			LeagueID:        &lID,
			RoundID:         &rID,
			PublicationType: PublicationType("banter"),
			Status:          StatusPublished,
			MediaType:       MediaTypePhoto,
			MediaURL:        outputPath,
			TextContent:     postHTML,
			MessageID:       &msgID,
		}
		_, _ = storage.Create(ctx, pub)
	}

	fmt.Printf("✅ Карточка аномалии успешно опубликована! Telegram Message ID: %d\n", msgID)
	return nil
}

// dispatchRefreshBanterCaptions перегенерирует полные тексты и обновляет подписи (editMessageCaption)
// у карточек аномалий, опубликованных за последние 36 часов.
func dispatchRefreshBanterCaptions(ctx context.Context, taskData config.TaskData, log *zap.Logger) error {
	pool := db.DBx.PGxPool
	if pool == nil {
		return fmt.Errorf("database connection pool is not initialized")
	}

	query := `
		SELECT id, message_id, league_id, round_id
		FROM telegram_publications
		WHERE publication_type = 'banter'
		  AND message_id IS NOT NULL
		  AND league_id IS NOT NULL
		  AND round_id IS NOT NULL
		  AND created_at >= NOW() - INTERVAL '36 hours'
	`
	var args []interface{}
	if lID := taskData.GetLeagueId(); lID > 0 {
		args = append(args, lID)
		query += " AND league_id = $1"
	}
	query += " ORDER BY id ASC;"

	rows, err := pool.Query(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("query recent banter publications: %w", err)
	}
	defer rows.Close()

	type banterPubRow struct {
		pubID     int64
		messageID int64
		leagueID  int
		roundID   int
	}
	var targets []banterPubRow
	for rows.Next() {
		var r banterPubRow
		if err := rows.Scan(&r.pubID, &r.messageID, &r.leagueID, &r.roundID); err != nil {
			return fmt.Errorf("scan banter pub row: %w", err)
		}
		targets = append(targets, r)
	}

	if len(targets) == 0 {
		fmt.Println("ℹ️ За последние 36 часов опубликованных карточек banter не найдено.")
		return nil
	}

	botUser := "football_data_lab_bot"
	shortName := "data_lab"
	if config.Config.WebApp != nil {
		if config.Config.WebApp.BotUsername != "" {
			botUser = strings.TrimPrefix(config.Config.WebApp.BotUsername, "@")
		}
		if config.Config.WebApp.BotShortName != "" {
			shortName = config.Config.WebApp.BotShortName
		}
	}

	tg := config.Config.TG
	if taskData.GetPublish() && (tg == nil || tg.BotToken == "" || tg.ChannelID == "") {
		return fmt.Errorf("telegram configuration missing")
	}

	for _, t := range targets {
		anomalies, aErr := analytics.FindRoundAnomalies(ctx, pool, t.leagueID, t.roundID)
		if aErr != nil || len(anomalies) == 0 {
			log.Warn("no anomalies found while refreshing banter caption",
				zap.Int64("pub_id", t.pubID),
				zap.Int("league_id", t.leagueID),
				zap.Int("round_id", t.roundID),
				zap.Error(aErr),
			)
			continue
		}

		best := anomalies[0]
		matchesURL := fmt.Sprintf("https://t.me/%s/%s?startapp=%d_matches", botUser, shortName, best.LeagueID)
		tableURL := fmt.Sprintf("https://t.me/%s/%s?startapp=%d_table", botUser, shortName, best.LeagueID)
		newCaption := copywriter.GenerateBanterPostHTML(best, matchesURL, tableURL)

		fmt.Printf("\n=== ОБНОВЛЕНИЕ ПОДПИСИ КАРТОЧКИ #%d (Message ID: %d, Лига: %d) ===\n%s\n",
			t.pubID, t.messageID, t.leagueID, newCaption)

		if !taskData.GetPublish() {
			continue
		}

		if err := EditMessageCaption(ctx, tg.BotToken, tg.ChannelID, t.messageID, newCaption, nil); err != nil {
			return fmt.Errorf("editMessageCaption for message %d (pub %d): %w", t.messageID, t.pubID, err)
		}

		if _, uErr := pool.Exec(ctx,
			"UPDATE telegram_publications SET text_content = $1, updated_at = NOW() WHERE id = $2",
			newCaption, t.pubID,
		); uErr != nil {
			log.Warn("failed to update text_content in telegram_publications", zap.Int64("pub_id", t.pubID), zap.Error(uErr))
		}

		fmt.Printf("✅ Подпись карточки Message ID %d успешно обновлена в Telegram и БД!\n", t.messageID)
	}

	return nil
}
