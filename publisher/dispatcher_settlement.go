package publisher

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"

	"github.com/Pastir/footballdata/analytics"
	"github.com/Pastir/footballdata/config"
	"github.com/Pastir/footballdata/db"
	"github.com/Pastir/footballdata/prediction"
	"github.com/jackc/pgx/v4/pgxpool"
	"go.uber.org/zap"
)

// SettledMatchDisplay описывает подготовленную строку матча для публикации итогов экспресса.
type SettledMatchDisplay struct {
	FixtureID      int
	LeagueID       int
	LeagueName     string
	CountryFlag    string
	HomeName       string
	AwayName       string
	ActualScoreFT  string
	SelectionShort string
	Odds           float64
	Status         prediction.BetStatus
}

type fixtureDisplayMeta struct {
	LeagueID int
	HomeName string
	AwayName string
}

// dispatchExpressSettlement позволяет вручную или по расписанию запустить расчёт и публикацию итогов экспресса
// через PublishToTelegram -type settleBets.
func dispatchExpressSettlement(ctx context.Context, taskData config.TaskData, log *zap.Logger) error {
	pool := db.DBx.PGxPool
	if pool == nil {
		return fmt.Errorf("database pool is not initialized")
	}

	predStorage := prediction.NewPGStorage(pool)
	_ = predStorage.EnsureSchema(ctx)

	scoreProvider := prediction.NewDBFixtureScoreProvider(pool)
	worker := prediction.NewSettlementWorker(predStorage, scoreProvider)

	newlySettled, err := worker.ProcessPendingWithResults(ctx)
	if err != nil {
		log.Warn("settlement worker returned error during dispatchExpressSettlement", zap.Error(err))
	}

	return PublishSettledPredictions(ctx, pool, predStorage, newlySettled, taskData.GetPublish(), taskData.GetForce(), log)
}

// PublishSettledPredictions публикует в Telegram-канал итоги рассчитанных экспрессов (с коэффициентами каждого исхода,
// общим коэффициентом прогноза и reply-ссылкой на исходный пятничный пост экспресса).
func PublishSettledPredictions(
	ctx context.Context,
	pool *pgxpool.Pool,
	predStorage *prediction.PGStorage,
	newlySettled []prediction.Prediction,
	publish bool,
	force bool,
	log *zap.Logger,
) error {
	if pool == nil {
		return fmt.Errorf("database pool is nil")
	}

	// Собираем как только что рассчитанные купоны, так и рассчитанные за последние 72 часа
	// (на случай, если предыдущая отправка в Telegram прервалась по сети).
	candidatesByID := make(map[int64]prediction.Prediction)
	var orderedIDs []int64
	for _, p := range newlySettled {
		candidatesByID[p.ID] = p
		orderedIDs = append(orderedIDs, p.ID)
	}

	if predStorage != nil {
		recent, rErr := predStorage.ListRecentSettledPredictions(ctx, time.Now().UTC().Add(-72*time.Hour))
		if rErr == nil {
			for _, p := range recent {
				if _, exists := candidatesByID[p.ID]; !exists {
					candidatesByID[p.ID] = p
					orderedIDs = append(orderedIDs, p.ID)
				}
			}
		}
	}

	if len(orderedIDs) == 0 {
		fmt.Println("ℹ️ Нет новых рассчитанных прогнозов для публикации итогов в Telegram.")
		return nil
	}

	storage := getStorage(ctx)
	var channelID int64
	if config.Config.TG != nil && config.Config.TG.ChannelID != "" {
		channelID, _ = strconv.ParseInt(config.Config.TG.ChannelID, 10, 64)
	}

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
	miniAppURL := fmt.Sprintf("https://t.me/%s/%s?startapp=all_matches", botUser, shortName)

	for _, predID := range orderedIDs {
		pred := candidatesByID[predID]
		if !isPredictionFullySettled(pred) {
			continue
		}

		// Идемпотентность: каждый рассчитанный купон публикуется ровно один раз (PubTypePrediction, round_id = pred.ID)
		if storage != nil && channelID != 0 && !force {
			already, err := storage.IsAlreadyPublished(ctx, channelID, PubTypePrediction, 0, int(pred.ID))
			if err == nil && already {
				continue
			}
		}

		itemsDisplay, mErr := enrichSettledItems(ctx, pool, pred.Items)
		if mErr != nil {
			log.Warn("failed to enrich settled prediction items", zap.Int64("prediction_id", pred.ID), zap.Error(mErr))
			continue
		}

		richPayload := BuildSettlementRichPayload(pred, itemsDisplay)
		htmlText := BuildSettlementHTMLText(pred, itemsDisplay, miniAppURL)

		if !publish {
			fmt.Printf("\n=== ИТОГИ ЭКСПРЕССА #%d (Нативная таблица: %d блоков) ===\n%s\n", pred.ID, len(richPayload.Blocks), htmlText)
			fmt.Println("ℹ️ Публикация итогов пропущена (-publish=false).")
			continue
		}

		tg := config.Config.TG
		if tg == nil || tg.BotToken == "" || tg.ChannelID == "" {
			return fmt.Errorf("telegram configuration missing")
		}

		// Находим message_id исходного пятничного поста экспресса для нативного Reply в Telegram
		var replyToMsgID int64
		if storage != nil && pred.PublicationID != nil && *pred.PublicationID > 0 {
			if origPub, gErr := storage.GetByID(ctx, *pred.PublicationID); gErr == nil && origPub != nil && origPub.MessageID != nil {
				replyToMsgID = *origPub.MessageID
			}
		}

		pubCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		msgID, sendErr := SendRichMessageWithReply(pubCtx, tg.BotToken, tg.ChannelID, richPayload, nil, replyToMsgID)
		if sendErr != nil {
			log.Warn("SendRichMessageWithReply failed for settlement, falling back to HTML message",
				zap.Int64("prediction_id", pred.ID),
				zap.Error(sendErr),
			)
			msgID, sendErr = SendTextMessageWithReply(pubCtx, tg.BotToken, tg.ChannelID, htmlText, nil, &LinkPreviewOptions{IsDisabled: true}, replyToMsgID)
		}
		cancel()

		if sendErr != nil {
			return fmt.Errorf("publish express settlement #%d: %w", pred.ID, sendErr)
		}

		fmt.Printf("✅ Итоги экспресса #%d (кэф %.2f, статус: %s) опубликованы в Telegram (Message ID: %d, reply_to: %d)!\n",
			pred.ID, pred.TotalOdds, pred.Status, msgID, replyToMsgID)

		if storage != nil {
			zeroLeague := 0
			predRoundID := int(pred.ID)
			metaBytes, _ := json.Marshal(map[string]interface{}{
				"prediction_id":       pred.ID,
				"status":              pred.Status,
				"total_odds":          pred.TotalOdds,
				"profit_units":        pred.ProfitUnits,
				"reply_to_message_id": replyToMsgID,
			})
			now := time.Now().UTC()
			pub := &Publication{
				ChannelID:       channelID,
				MessageID:       &msgID,
				PublicationType: PubTypePrediction,
				LeagueID:        &zeroLeague,
				RoundID:         &predRoundID,
				Title:           fmt.Sprintf("Итоги экспресса #%d (кэф %.2f)", pred.ID, pred.TotalOdds),
				TextContent:     htmlText,
				MediaType:       MediaTypeText,
				Metadata:        metaBytes,
				Status:          StatusPublished,
				PublishedAt:     &now,
			}
			if _, sErr := storage.Create(ctx, pub); sErr != nil {
				log.Warn("failed to record express settlement publication", zap.Int64("prediction_id", pred.ID), zap.Error(sErr))
			}
		}
	}

	return nil
}

func isPredictionFullySettled(pred prediction.Prediction) bool {
	if pred.Status != prediction.StatusWon && pred.Status != prediction.StatusLost && pred.Status != prediction.StatusRefund {
		return false
	}
	if len(pred.Items) == 0 {
		return false
	}
	for _, it := range pred.Items {
		if it.SettlementStatus == prediction.StatusPending || strings.TrimSpace(it.ActualScoreFT) == "" {
			return false
		}
	}
	return true
}

func enrichSettledItems(ctx context.Context, pool *pgxpool.Pool, items []prediction.PredictionItem) ([]SettledMatchDisplay, error) {
	if len(items) == 0 {
		return nil, nil
	}

	fixtureIDs := make([]int64, 0, len(items))
	for _, it := range items {
		fixtureIDs = append(fixtureIDs, int64(it.FixtureID))
	}

	const query = `
		SELECT pf.id,
		       pf.league_id,
		       COALESCE(NULLIF(pth.locale->'ru'->>'short', ''), NULLIF(pth.locale->'ru'->>'long', ''), pth.name) AS home_name,
		       COALESCE(NULLIF(pta.locale->'ru'->>'short', ''), NULLIF(pta.locale->'ru'->>'long', ''), pta.name) AS away_name
		FROM provider_fixtures pf
		JOIN provider_fixtures_participants fph ON fph.fixture_id = pf.id AND fph.location = 'home'
		JOIN provider_teams pth ON pth.id = fph.participant_id
		JOIN provider_fixtures_participants fpa ON fpa.fixture_id = pf.id AND fpa.location = 'away'
		JOIN provider_teams pta ON pta.id = fpa.participant_id
		WHERE pf.id = ANY($1)
	`

	rows, err := pool.Query(ctx, query, fixtureIDs)
	if err != nil {
		return nil, fmt.Errorf("query fixture display meta: %w", err)
	}
	defer rows.Close()

	metaByFixture := make(map[int]fixtureDisplayMeta, len(items))
	for rows.Next() {
		var fID int64
		var m fixtureDisplayMeta
		if err := rows.Scan(&fID, &m.LeagueID, &m.HomeName, &m.AwayName); err != nil {
			return nil, fmt.Errorf("scan fixture display meta: %w", err)
		}
		metaByFixture[int(fID)] = m
	}

	result := make([]SettledMatchDisplay, 0, len(items))
	for _, it := range items {
		meta := metaByFixture[it.FixtureID]
		leagueID := it.LeagueID
		if leagueID == 0 {
			leagueID = meta.LeagueID
		}
		leagueName, flag := analytics.GetLeagueNameAndFlag(leagueID)
		homeName := meta.HomeName
		if homeName == "" {
			homeName = fmt.Sprintf("Team #%d", it.HomeTeamID)
		}
		awayName := meta.AwayName
		if awayName == "" {
			awayName = fmt.Sprintf("Team #%d", it.AwayTeamID)
		}

		result = append(result, SettledMatchDisplay{
			FixtureID:      it.FixtureID,
			LeagueID:       leagueID,
			LeagueName:     leagueName,
			CountryFlag:    flag,
			HomeName:       homeName,
			AwayName:       awayName,
			ActualScoreFT:  strings.TrimSpace(it.ActualScoreFT),
			SelectionShort: FormatSelectionShort(it.MarketKey, it.Selection),
			Odds:           it.Odds,
			Status:         it.SettlementStatus,
		})
	}

	return result, nil
}

// FormatSelectionShort преобразует код выбора в компактную русскую метку прогноза.
func FormatSelectionShort(marketKey prediction.MarketKey, selection string) string {
	s := strings.TrimSpace(selection)
	lower := strings.ToLower(s)
	switch marketKey {
	case prediction.MarketKey1X2:
		switch lower {
		case "1", "home", "п1":
			return "П1"
		case "x", "х", "draw", "ничья":
			return "Ничья (X)"
		case "2", "away", "п2":
			return "П2"
		}
	case prediction.MarketKeyDoubleChance:
		return strings.ToUpper(s)
	case prediction.MarketKeyBTTS:
		switch lower {
		case "yes", "да":
			return "ОЗ: Да"
		case "no", "нет":
			return "ОЗ: Нет"
		}
	case prediction.MarketKeyOverUnder:
		if strings.HasPrefix(lower, "over") {
			return "ТБ " + strings.TrimSpace(s[4:])
		}
		if strings.HasPrefix(lower, "under") {
			return "ТМ " + strings.TrimSpace(s[5:])
		}
	}
	return s
}

func extractScopeFromTitle(title string) string {
	if idx := strings.Index(title, " — "); idx > 0 {
		return strings.TrimSpace(title[:idx])
	}
	if strings.TrimSpace(title) != "" {
		return strings.TrimSpace(title)
	}
	return "Топ-чемпионаты Европы"
}

func statusEmoji(status prediction.BetStatus) string {
	switch status {
	case prediction.StatusWon:
		return "✅"
	case prediction.StatusRefund:
		return "♻️"
	default:
		return "❌"
	}
}

// BuildSettlementRichPayload строит нативное табличное сообщение Telegram (Bot API 10.1+)
// с результатами каждого матча, индивидуальными кэфами и общим коэффициентом прогноза.
func BuildSettlementRichPayload(pred prediction.Prediction, items []SettledMatchDisplay) RichMessagePayload {
	var blocks []RichBlock

	wonLegs := 0
	for _, it := range items {
		if it.Status == prediction.StatusWon {
			wonLegs++
		}
	}
	totalLegs := len(items)

	var mainHeading string
	switch pred.Status {
	case prediction.StatusWon:
		mainHeading = fmt.Sprintf("✅ ИТОГИ ЭКСПРЕССА ТУРА: ПРОГНОЗ ЗАШЁЛ! (КЭФ %.2f)", pred.TotalOdds)
	case prediction.StatusRefund:
		mainHeading = fmt.Sprintf("♻️ ИТОГИ ЭКСПРЕССА ТУРА: ВОЗВРАТ (КЭФ %.2f)", pred.TotalOdds)
	default:
		mainHeading = fmt.Sprintf("📊 ИТОГИ ЭКСПРЕССА ТУРА · КЭФ ПРОГНОЗА %.2f", pred.TotalOdds)
	}

	blocks = append(blocks, RichBlock{
		Type: "heading",
		Size: 3,
		Text: mainHeading,
	})

	scopeTitle := extractScopeFromTitle(pred.Title)
	blocks = append(blocks, RichBlock{
		Type: "heading",
		Size: 4,
		Text: fmt.Sprintf("🏆 %s · СЫГРАЛО %d ИЗ %d СОБЫТИЙ", strings.ToUpper(scopeTitle), wonLegs, totalLegs),
	})

	// Таблица исходов матчей купона
	var matchCells [][]RichBlockTableCell
	matchCells = append(matchCells, []RichBlockTableCell{
		{Text: "Матч", Align: "left", IsHeader: true},
		{Text: "Счёт", Align: "center", IsHeader: true},
		{Text: "Выбор · Кэф", Align: "center", IsHeader: true},
		{Text: "Итог", Align: "center", IsHeader: true},
	})

	for _, it := range items {
		pair := fmt.Sprintf("%s — %s", it.HomeName, it.AwayName)
		if it.CountryFlag != "" {
			pair = fmt.Sprintf("%s %s", it.CountryFlag, pair)
		}
		pickOdds := fmt.Sprintf("%s · %.2f", it.SelectionShort, it.Odds)

		matchCells = append(matchCells, []RichBlockTableCell{
			{Text: pair, Align: "left"},
			{Text: it.ActualScoreFT, Align: "center", IsHeader: true},
			{Text: pickOdds, Align: "center"},
			{Text: statusEmoji(it.Status), Align: "center"},
		})
	}

	blocks = append(blocks, RichBlock{
		Type:       "table",
		IsBordered: true,
		IsStriped:  true,
		IsCompact:  true,
		Cells:      matchCells,
	})

	// Сводная таблица по коэффициенту и итогу купона
	var summaryCells [][]RichBlockTableCell
	summaryCells = append(summaryCells, []RichBlockTableCell{
		{Text: "Коэффициент прогноза", IsHeader: true, Align: "left"},
		{Text: fmt.Sprintf("%.2f", pred.TotalOdds), IsHeader: true, Align: "center"},
	})
	summaryCells = append(summaryCells, []RichBlockTableCell{
		{Text: "Угадано событий", Align: "left"},
		{Text: fmt.Sprintf("%d из %d", wonLegs, totalLegs), Align: "center"},
	})

	var statusLabel string
	switch pred.Status {
	case prediction.StatusWon:
		statusLabel = fmt.Sprintf("✅ ВЫИГРЫШ (%+.2f флэт-юнита)", pred.ProfitUnits)
	case prediction.StatusRefund:
		statusLabel = "♻️ ВОЗВРАТ СТАВКИ (0.00u)"
	default:
		statusLabel = "❌ КУПОН НЕ СЫГРАЛ (-1.00u)"
	}
	summaryCells = append(summaryCells, []RichBlockTableCell{
		{Text: "Итог по купону", Align: "left"},
		{Text: statusLabel, Align: "center", IsHeader: pred.Status == prediction.StatusWon},
	})

	blocks = append(blocks, RichBlock{
		Type:       "table",
		IsBordered: true,
		IsStriped:  true,
		IsCompact:  true,
		Cells:      summaryCells,
	})

	return RichMessagePayload{Blocks: blocks}
}

// BuildSettlementHTMLText формирует HTML-версию отчёта по экспрессу (для логов, превью и резервной отправки).
func BuildSettlementHTMLText(pred prediction.Prediction, items []SettledMatchDisplay, miniAppURL string) string {
	var b strings.Builder

	wonLegs := 0
	for _, it := range items {
		if it.Status == prediction.StatusWon {
			wonLegs++
		}
	}
	totalLegs := len(items)

	switch pred.Status {
	case prediction.StatusWon:
		b.WriteString(fmt.Sprintf("✅ <b>ИТОГИ ЭКСПРЕССА ТУРА: ПРОГНОЗ ЗАШЁЛ! (КЭФ %.2f)</b>\n", pred.TotalOdds))
	case prediction.StatusRefund:
		b.WriteString(fmt.Sprintf("♻️ <b>ИТОГИ ЭКСПРЕССА ТУРА: ВОЗВРАТ (КЭФ %.2f)</b>\n", pred.TotalOdds))
	default:
		b.WriteString(fmt.Sprintf("📊 <b>ИТОГИ ЭКСПРЕССА ТУРА · КЭФ ПРОГНОЗА %.2f</b>\n", pred.TotalOdds))
	}

	scopeTitle := html.EscapeString(extractScopeFromTitle(pred.Title))
	b.WriteString(fmt.Sprintf("<i>%s · Угадано %d из %d событий</i>\n\n", scopeTitle, wonLegs, totalLegs))

	b.WriteString("<blockquote>")
	for _, it := range items {
		flag := ""
		if it.CountryFlag != "" {
			flag = it.CountryFlag + " "
		}
		b.WriteString(fmt.Sprintf("%s <b>%s%s — %s</b> (<code>%s</code>)\n",
			statusEmoji(it.Status),
			flag,
			html.EscapeString(it.HomeName),
			html.EscapeString(it.AwayName),
			html.EscapeString(it.ActualScoreFT),
		))
		b.WriteString(fmt.Sprintf("   Прогноз: <b>%s</b> · Кэф <code>%.2f</code>\n",
			html.EscapeString(it.SelectionShort),
			it.Odds,
		))
	}
	b.WriteString("</blockquote>\n\n")

	b.WriteString(fmt.Sprintf("🎯 <b>Итоговый коэффициент прогноза:</b> <code>%.2f</code>\n", pred.TotalOdds))
	switch pred.Status {
	case prediction.StatusWon:
		b.WriteString(fmt.Sprintf("💰 <b>Результат (флэт 1.0u):</b> <code>%+.2f u</code> — купон полностью сыграл!", pred.ProfitUnits))
	case prediction.StatusRefund:
		b.WriteString("♻️ <b>Результат:</b> <code>0.00 u</code> — возврат по купону.")
	default:
		b.WriteString(fmt.Sprintf("📌 <b>Результат (флэт 1.0u):</b> <code>%.2f u</code> (%d из %d исходов верны).", pred.ProfitUnits, wonLegs, totalLegs))
	}

	if miniAppURL != "" {
		b.WriteString(fmt.Sprintf("\n\n<a href=\"%s\">Статистика и матчи в Data Lab</a>", miniAppURL))
	}

	return b.String()
}
