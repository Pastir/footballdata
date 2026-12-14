package publisher

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Pastir/footballdata/analytics"
	"github.com/Pastir/footballdata/config"
	"github.com/Pastir/footballdata/copywriter"
	"github.com/Pastir/footballdata/db"
	"github.com/Pastir/footballdata/logs"
	"github.com/Pastir/footballdata/renderer"
	"github.com/Pastir/footballdata/viewmodel"
	"github.com/jackc/pgx/v4/pgxpool"
	"go.uber.org/zap"
)

var ensureSchemaOnce sync.Once

func getStorage(ctx context.Context) *PGStorage {
	if db.DBx.PGxPool == nil {
		return nil
	}
	s := NewPGStorage(db.DBx.PGxPool)
	ensureSchemaOnce.Do(func() {
		_ = s.EnsureSchema(ctx)
	})
	return s
}

// Dispatch координирует запуск публикации по переданному типу контента.
func Dispatch(ctx context.Context, taskData config.TaskData) error {
	log := logs.Logs["access"]
	if log == nil {
		l, _ := zap.NewDevelopment()
		log = l
	}

	pubType := taskData.GetType()
	if pubType == "" {
		return fmt.Errorf("empty -type parameter. Use: table, roundFixtures, roundResults, previewMatch, roundDigest")
	}

	log.Info("dispatcher start",
		zap.String("task", taskData.Name()),
		zap.String("type", pubType),
		zap.Int("leagueId", taskData.GetLeagueId()),
		zap.Bool("publish", taskData.GetPublish()),
	)

	switch pubType {
	case "table", "standings":
		return dispatchTable(ctx, taskData, log)
	case "roundFixtures", "fixtures":
		return dispatchRoundFixtures(ctx, taskData, log)
	case "weekendHub", "hub", "schedule5Leagues", "scheduleAll", "scheduleTop5", "weekendSchedule", "scheduleOnly", "postVariants", "variants", "nativeTable", "richTable", "tableNative", "albumOnly", "weekendAlbum", "topMatches", "top5Matches", "centralMatches", "topMatchesAlbum", "topMatchesTable", "topMatchesNative", "topMatchesHub":
		return dispatchWeekendHub(ctx, taskData, log)
	case "roundResults", "results", "tuesdaySummary", "roundLeaders", "postRound":
		return dispatchRoundResults(ctx, taskData, log)
	case "previewMatch", "preview":
		return dispatchPreviewMatch(ctx, taskData, log)
	case "roundDigest", "digest", "interactive":
		return dispatchRoundDigest(ctx, taskData, log)
	case "leaders", "topscorers":
		return dispatchLeaders(ctx, taskData, log)
	case "leadersEuro", "euroLeaders":
		return dispatchLeadersEuro(ctx, taskData, log)
	case "facts", "streaks", "factCard":
		return dispatchFacts(ctx, taskData, log)
	case "refreshFacts", "repairFacts", "updateFactsCards":
		return dispatchRefreshFacts(ctx, taskData, log)
	case "recalculateStreaks", "computeStreaks":
		return dispatchRecalculateStreaks(ctx, taskData, log)
	case "catalog", "leagues", "activeLeagues":
		return dispatchCatalog(ctx, taskData, log)
	case "syncAll", "syncData", "generateAll":
		return dispatchSyncAll(ctx, taskData, log)
	case "express", "accumulator", "smartBet", "smartExpress", "expressBet":
		return dispatchExpressWithMode(ctx, taskData, log, "smart")
	case "express1x2", "1x2", "1x2Express":
		return dispatchExpressWithMode(ctx, taskData, log, "express1x2")
	case "double1x2", "dailyDouble", "double":
		return dispatchExpressWithMode(ctx, taskData, log, "double1x2")
	case "banter", "anomaly", "anomalyCard", "banterCard":
		return dispatchBanter(ctx, taskData, log)
	case "refreshBanter", "repairBanter", "updateBanterCaptions":
		return dispatchRefreshBanterCaptions(ctx, taskData, log)
	case "rescheduledFixtures", "postponedFixtures", "midweekSingle":
		return dispatchRescheduledFixtures(ctx, taskData, log)
	case "settleBets", "expressResult", "expressResults", "settlement":
		return dispatchExpressSettlement(ctx, taskData, log)
	case "deleteMessages", "deleteMessage":
		return dispatchDeleteMessages(ctx, taskData, log)
	default:
		return fmt.Errorf("unsupported -type '%s'. Valid types: table, roundFixtures, schedule5Leagues, roundResults, express, previewMatch, roundDigest, leaders, facts, recalculateStreaks, catalog, syncAll, banter", pubType)
	}
}



// roundExportPayload описывает структуру выгрузки данных тура для Telegram Mini App.
type roundExportPayload = analytics.RoundExportPayload




// dispatchPreviewMatch подготавливает и публикует карточку превью матча.
func dispatchPreviewMatch(ctx context.Context, taskData config.TaskData, log *zap.Logger) error {
	fixtureIDStr := taskData.GetFixtureId()
	if fixtureIDStr == "" {
		return fmt.Errorf("-fixturesId is required for previewMatch (e.g. -fixturesId 18535518)")
	}

	fixtureID, err := strconv.Atoi(fixtureIDStr)
	if err != nil {
		return fmt.Errorf("invalid fixture ID '%s': %w", fixtureIDStr, err)
	}

	leagueID := taskData.GetLeagueId()
	if leagueID == 0 {
		leagueID = 8
	}

	outputPath := taskData.GetOutput()
	if outputPath == "" {
		outputPath = fmt.Sprintf("match_preview_%d.png", fixtureID)
	}

	log.Info("previewMatch initiated", zap.Int("fixtureId", fixtureID), zap.Int("leagueId", leagueID))

	pool := db.DBx.PGxPool
	if pool == nil {
		return fmt.Errorf("database pool is not initialized")
	}

	m, err := analytics.GetFixtureLiveDetails(ctx, pool, int64(fixtureID), taskData.GetLocale())
	if err != nil {
		return fmt.Errorf("GetFixtureLiveDetails(%d): %w", fixtureID, err)
	}

	venue := "Стадион"
	if m.VenueName != nil && *m.VenueName != "" {
		venue = *m.VenueName
	}

	headerVM := viewmodel.MatchHeaderViewModel{
		LeagueName:   strings.ToUpper(m.LeagueName),
		RoundTitle:   fmt.Sprintf("ТУР %s", m.RoundName),
		BadgeTitle:   "ПРЕВЬЮ МАТЧА",
		HomeTeamName: strings.ToUpper(m.TeamHomeName),
		HomeTeamCode: getTeamShortCode(m.TeamHomeName),
		HomeTeamLogo: m.TeamHomeLogo,
		AwayTeamName: strings.ToUpper(m.TeamAwayName),
		AwayTeamCode: getTeamShortCode(m.TeamAwayName),
		AwayTeamLogo: m.TeamAwayLogo,
		KickoffTime:  m.FixtureStart.UTC().Format("15:04"),
		KickoffDate:  m.FixtureStart.UTC().Format("02.01"),
		Venue:        venue,
		Timezone:     "UTC",
		OddsHome:     m.Odds.HomeOdds,
		OddsDraw:     m.Odds.DrawOdds,
		OddsAway:     m.Odds.AwayOdds,
	}

	tmplPath := filepath.Join("template", "match_header_template.html")
	if err := renderer.RenderMatchHeaderPNG(headerVM, tmplPath, outputPath); err != nil {
		return fmt.Errorf("RenderMatchHeaderPNG: %w", err)
	}

	caption := fmt.Sprintf("🔥 <b>%s — %s</b>\n🏆 %s · Тур %s · %s UTC",
		m.TeamHomeName, m.TeamAwayName, m.LeagueName, m.RoundName, m.FixtureStart.UTC().Format("02.01 15:04"))
	fmt.Printf("✅ Карточка матча #%d (%s — %s) отрендерена: %s\n", fixtureID, m.TeamHomeName, m.TeamAwayName, outputPath)

	if !taskData.GetPublish() {
		return nil
	}

	return publishToTelegram(ctx, taskData, PubTypePrediction, m.LeagueID, m.SeasonID, m.RoundID, fixtureID, fmt.Sprintf("%s — %s", m.TeamHomeName, m.TeamAwayName), caption, outputPath, log)
}

// publishToTelegram отправляет контент в Telegram и сохраняет запись в БД.
func publishToTelegram(
	ctx context.Context,
	taskData config.TaskData,
	pubType PublicationType,
	leagueID, seasonID, roundID, fixtureID int,
	title, caption, filePath string,
	log *zap.Logger,
) error {
	tg := config.Config.TG
	if tg == nil || tg.BotToken == "" || tg.ChannelID == "" {
		return fmt.Errorf("telegram configuration missing (BotToken or ChannelID is empty)")
	}

	channelID, _ := strconv.ParseInt(tg.ChannelID, 10, 64)
	storage := getStorage(ctx)

	// Проверка идемпотентности: не публиковать повторно без флага -force
	if storage != nil && !taskData.GetForce() {
		already, err := storage.IsAlreadyPublished(ctx, channelID, pubType, leagueID, roundID)
		if err == nil && already {
			log.Info("already published, skipping duplicate publication (use -force to override)",
				zap.String("type", string(pubType)),
				zap.Int("league_id", leagueID),
				zap.Int("round_id", roundID),
			)
			fmt.Printf("ℹ️ Материал (%s, лига %d, тур %d) уже был опубликован в канале %s. Для повторной отправки укажите флаг -force\n", pubType, leagueID, roundID, tg.ChannelID)
			return nil
		}
	}

	pubCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	log.Info("publishing to telegram",
		zap.String("channel", tg.ChannelID),
		zap.String("file", filePath),
		zap.String("type", string(pubType)),
	)

	var (
		msgID  int64
		pubErr error
	)

	if taskData.GetAsDocument() {
		msgID, pubErr = SendDocumentWithResult(pubCtx, tg.BotToken, tg.ChannelID, caption, filePath)
	} else {
		msgID, pubErr = SendPhotoWithResult(pubCtx, tg.BotToken, tg.ChannelID, caption, filePath)
	}

	if pubErr != nil {
		return fmt.Errorf("telegram send failed: %w", pubErr)
	}

	log.Info("published to telegram successfully",
		zap.String("channel", tg.ChannelID),
		zap.Int64("message_id", msgID),
	)
	fmt.Printf("✅ Успешно опубликовано в Telegram (%s)! Message ID: %d\n", tg.ChannelID, msgID)

	// Запись в хранилище истории telegram_publications
	if storage != nil {
		pub := &Publication{
			ChannelID:       channelID,
			MessageID:       &msgID,
			PublicationType: pubType,
			LeagueID:        &leagueID,
			SeasonID:        &seasonID,
			RoundID:         &roundID,
			Title:           title,
			TextContent:     caption,
			MediaURL:        filePath,
			MediaType:       MediaTypePhoto,
			Status:          StatusPublished,
		}
		if fixtureID > 0 {
			pub.FixtureID = &fixtureID
		}
		if taskData.GetAsDocument() {
			pub.MediaType = MediaTypeDocument
		}

		if _, err := storage.Create(ctx, pub); err != nil {
			log.Warn("failed to record publication to db", zap.Error(err))
		}
	}

	return nil
}

// dispatchRoundDigest формирует и публикует интерактивный дайджест тура:
// 1. Рендерит турнирную таблицу и расписание в PNG.
// 2. Сохраняет их в постоянное медиа-хранилище SSD: /extssd/.../{league}/{season}/{round}/*.png.
// 3. Формирует текст превью с акцентом на Матч дня (Match of the Day).
// 4. Добавляет Telegram WebApp кнопки для нативного просмотра в мессенджере.
func dispatchRoundDigest(ctx context.Context, taskData config.TaskData, log *zap.Logger) error {
	pool := db.DBx.PGxPool
	if pool == nil {
		return fmt.Errorf("database pool is not initialized")
	}

	leagueID := taskData.GetLeagueId()
	if leagueID == 0 {
		leagueID = 8 // Default: Premier League
	}

	info, err := analytics.GetLeagueSeasonInfo(ctx, pool, leagueID)
	if err != nil {
		return fmt.Errorf("GetLeagueSeasonInfo: %w", err)
	}
	info.Locale = taskData.GetLocale()

	if taskData.GetRoundId() > 0 {
		info.CurrRoundID = taskData.GetRoundId()
		info.NextRoundID = taskData.GetRoundId()
	}

	matches, err := analytics.GetNextRoundFixtures(ctx, pool, &info)
	if err != nil {
		return fmt.Errorf("GetNextRoundFixtures: %w", err)
	}
	if len(matches) == 0 {
		return fmt.Errorf("no upcoming round fixtures found for league %d", leagueID)
	}

	// Определение ID и номера тура
	roundID := info.NextRoundID
	if roundID == 0 && len(matches) > 0 {
		roundID = matches[0].RoundID
	}
	roundNum := info.NextRoundName
	if roundNum == "" && len(matches) > 0 {
		roundNum = strconv.Itoa(roundID)
	}

	leagueName := "АПЛ"
	if info.LeagueID != 8 && info.LeagueName != "" {
		leagueName = info.LeagueName
	}

	// Настройка путей хранения медиа
	mediaDir := "/extssd/footballstats/public/media"
	if config.Config.WebApp != nil && config.Config.WebApp.MediaDir != "" {
		mediaDir = config.Config.WebApp.MediaDir
	}

	roundDir := filepath.Join(mediaDir, strconv.Itoa(info.LeagueID), strconv.Itoa(info.SeasonID), strconv.Itoa(roundID))
	if err := os.MkdirAll(roundDir, 0755); err != nil {
		log.Warn("cannot create round media dir on external storage, fallback to local", zap.Error(err))
	}

	standingsPath := filepath.Join(roundDir, "standings.png")
	fixturesPath := filepath.Join(roundDir, "round_fixtures.png")

	// 1. Рендер Турнирной Таблицы
	rows, err := analytics.GetCurrentStandings(ctx, pool, &info)
	if err != nil {
		return fmt.Errorf("GetCurrentStandings: %w", err)
	}
	stats := analytics.GetKeyStats(rows)
	insight := analytics.BuildInsight(rows)

	tableVM := viewmodel.BuildTableViewModel(info, rows, nil, nil, nil, insight, stats)
	tableTmpl := filepath.Join("template", "football_table_template.html")
	log.Info("rendering standings PNG for digest", zap.String("output", standingsPath))
	if err = renderer.RenderStandingsPNG(tableVM, tableTmpl, standingsPath); err != nil {
		return fmt.Errorf("RenderStandingsPNG: %w", err)
	}
	_ = copyFile(standingsPath, "standings.png")

	// 2. Рендер Расписания Тура
	candidates := analytics.BuildMatchCandidates(matches)
	_, _ = analytics.GetOrComputeMatchOfRound(ctx, pool, &info, candidates)
	fixturesVM := viewmodel.BuildRoundFixturesViewModel(info, matches, taskData.GetTimezone())
	fixturesTmpl := filepath.Join("template", "round_fixtures_template.html")
	log.Info("rendering round fixtures PNG for digest", zap.String("output", fixturesPath))
	if err = renderer.RenderRoundFixturesPNG(fixturesVM, fixturesTmpl, fixturesPath); err != nil {
		return fmt.Errorf("RenderRoundFixturesPNG: %w", err)
	}
	_ = copyFile(fixturesPath, "round_fixtures.png")

	// 3. Рендер Шапки Матча Тура (Master Hybrid)
	headerPath := filepath.Join(roundDir, "match_header.png")
	var hasHeaderPNG bool
	var featuredMatch *viewmodel.FixtureMatchItem = fixturesVM.FeaturedMatch

	if featuredMatch != nil {
		fm := *featuredMatch
		headerVM := viewmodel.MatchHeaderViewModel{
			LeagueName:   leagueName,
			RoundTitle:   fmt.Sprintf("ТУР %s", roundNum),
			BadgeTitle:   "МАТЧ ТУРА",
			HomeTeamName: strings.ToUpper(fm.HomeTeamName),
			HomeTeamCode: getTeamShortCode(fm.HomeTeamName),
			HomeTeamLogo: fm.HomeTeamLogo,
			AwayTeamName: strings.ToUpper(fm.AwayTeamName),
			AwayTeamCode: getTeamShortCode(fm.AwayTeamName),
			AwayTeamLogo: fm.AwayTeamLogo,
			KickoffTime:  fm.KickoffTime,
			Venue:        fm.Venue,
			Timezone:     taskData.GetTimezone(),
			HomeRank:     fm.HomeRank,
			AwayRank:     fm.AwayRank,
			OddsHome:     fm.OddsHome,
			OddsDraw:     fm.OddsDraw,
			OddsAway:     fm.OddsAway,
			ProbHome:     fm.ProbHome,
			ProbDraw:     fm.ProbDraw,
			ProbAway:     fm.ProbAway,
		}
		headerTmpl := filepath.Join("template", "match_header_template.html")
		log.Info("rendering match header PNG for digest", zap.String("output", headerPath))
		if err := renderer.RenderMatchHeaderPNG(headerVM, headerTmpl, headerPath); err != nil {
			log.Warn("RenderMatchHeaderPNG failed, falling back to text", zap.Error(err))
		} else {
			_ = copyFile(headerPath, "match_header.png")
			hasHeaderPNG = true
			log.Info("match header PNG rendered successfully", zap.String("file", headerPath))
		}
	}



	// 4. Формирование нативной ссылки на Mini App (t.me/<bot>/<short_name>)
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

	tableURL := fmt.Sprintf("https://t.me/%s/%s?startapp=%d_table", botUser, shortName, info.LeagueID)
	fixturesURL := fmt.Sprintf("https://t.me/%s/%s?startapp=%d_matches", botUser, shortName, info.LeagueID)

	// В новом нативном стиле Telegram ссылки на Mini App размещаются внутри текста,
	// а инлайн-клавиатура не передается (nil) для отображения нативной плашки комментариев Telegram.
	var keyboard *InlineKeyboardMarkup = nil

	// 5. Формирование текста поста с динамическим сравнением
	var postText string
	if featuredMatch != nil {
		fm := *featuredMatch

		// Извлечение голов из standings
		var homeGF, homeGA, awayGF, awayGA float64
		var hasHomeGoals, hasAwayGoals bool
		for _, r := range rows {
			if r.TeamID == fm.HomeTeamID {
				if r.Played > 0 {
					homeGF = float64(r.GF) / float64(r.Played)
					homeGA = float64(r.GA) / float64(r.Played)
					hasHomeGoals = true
				}
			}
			if r.TeamID == fm.AwayTeamID {
				if r.Played > 0 {
					awayGF = float64(r.GF) / float64(r.Played)
					awayGA = float64(r.GA) / float64(r.Played)
					hasAwayGoals = true
				}
			}
		}

		metrics := buildMatchComparisonMetrics(fm, homeGF, homeGA, hasHomeGoals, awayGF, awayGA, hasAwayGoals)
		hCode := getTeamShortCode(fm.HomeTeamName)
		aCode := getTeamShortCode(fm.AwayTeamName)
		tableStr := copywriter.FormatDynamicComparisonTable(hCode, aCode, fm.OddsHome, fm.OddsDraw, fm.OddsAway, metrics)
		intrigueStr := copywriter.GenerateMatchIntrigue(fm, nil)

		postText = copywriter.BuildInteractiveDigestCaption(tableStr, intrigueStr)
	} else {
		postText = copywriter.BuildInteractivePostText(info, fixturesVM, matches, leagueName, roundNum)
	}
	postText = fmt.Sprintf("%s\n\n<a href=\"%s\">Все матчи</a> · <a href=\"%s\">Турнирная таблица</a>", postText, fixturesURL, tableURL)

	if !taskData.GetPublish() {
		fmt.Printf("Интерактивный дайджест готов (-publish=false).\nТаблица: %s\nРасписание: %s\nШапка: %s\nТекст:\n%s\n", standingsPath, fixturesPath, headerPath, postText)
		return nil
	}

	// 6. Публикация в Telegram
	tg := config.Config.TG
	if tg == nil || tg.BotToken == "" || tg.ChannelID == "" {
		return fmt.Errorf("telegram configuration missing (BotToken or ChannelID is empty)")
	}

	channelID, _ := strconv.ParseInt(tg.ChannelID, 10, 64)
	storage := getStorage(ctx)

	// Проверка идемпотентности: защита от случайных дубликатов публикаций
	if storage != nil && !taskData.GetForce() {
		already, err := storage.IsAlreadyPublished(ctx, channelID, PubTypeRoundDigest, info.LeagueID, roundID)
		if err == nil && already {
			log.Info("round digest already published, skipping duplicate publication (use -force to override)",
				zap.String("type", string(PubTypeRoundDigest)),
				zap.Int("league_id", info.LeagueID),
				zap.Int("round_id", roundID),
			)
			fmt.Printf("ℹ️ Интерактивный дайджест (лига %d, тур %d) уже был опубликован в канале %s. Для повторной отправки укажите флаг -force\n", info.LeagueID, roundID, tg.ChannelID)
			return nil
		}
	}

	pubCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	log.Info("publishing interactive digest to telegram",
		zap.String("channel", tg.ChannelID),
		zap.String("league", leagueName),
		zap.String("round", roundNum),
		zap.Bool("hasPhotoHeader", hasHeaderPNG),
	)

	var (
		msgID  int64
		pubErr error
	)
	if hasHeaderPNG {
		msgID, pubErr = SendPhotoWithKeyboard(pubCtx, tg.BotToken, tg.ChannelID, postText, headerPath, keyboard)
	} else {
		msgID, pubErr = SendTextMessageWithKeyboard(pubCtx, tg.BotToken, tg.ChannelID, postText, keyboard)
	}
	if pubErr != nil {
		return fmt.Errorf("SendToTelegram failed: %w", pubErr)
	}

	log.Info("interactive digest published successfully",
		zap.String("channel", tg.ChannelID),
		zap.Int64("message_id", msgID),
	)
	fmt.Printf("✅ Интерактивный дайджест опубликован в Telegram (%s)! Message ID: %d\n", tg.ChannelID, msgID)

	// Запись в БД
	if storage != nil {
		pub := &Publication{
			ChannelID:       channelID,
			MessageID:       &msgID,
			PublicationType: PubTypeRoundDigest,
			LeagueID:        &info.LeagueID,
			SeasonID:        &info.SeasonID,
			RoundID:         &roundID,
			Title:           fmt.Sprintf("%s — %s: Интерактивный дайджест", leagueName, roundNum),
			TextContent:     postText,
			MediaURL:        standingsPath,
			MediaType:       MediaTypePhoto,
			Status:          StatusPublished,
		}
		if hasHeaderPNG {
			pub.MediaURL = headerPath
		}
		if _, saveErr := storage.Create(ctx, pub); saveErr != nil {
			log.Warn("failed to record publication to database", zap.Error(saveErr))
		}
	}

	return nil
}

func buildMatchComparisonMetrics(
	fm viewmodel.FixtureMatchItem,
	homeGF, homeGA float64, hasHomeGoals bool,
	awayGF, awayGA float64, hasAwayGoals bool,
) []copywriter.MatchMetricRow {
	var metrics []copywriter.MatchMetricRow

	// 1. Форма (до 5 матчей)
	if len(fm.HomeForm) > 0 || len(fm.AwayForm) > 0 {
		metrics = append(metrics, copywriter.MatchMetricRow{
			Label:   "форма",
			HomeVal: copywriter.FormatForm(fm.HomeForm, 5, ""),
			AwayVal: copywriter.FormatForm(fm.AwayForm, 5, ""),
		})
	}

	// 2. Место
	if fm.HomeRank > 0 || fm.AwayRank > 0 {
		hRank := "-"
		if fm.HomeRank > 0 {
			hRank = fmt.Sprintf("%d", fm.HomeRank)
		}
		aRank := "-"
		if fm.AwayRank > 0 {
			aRank = fmt.Sprintf("%d", fm.AwayRank)
		}
		metrics = append(metrics, copywriter.MatchMetricRow{
			Label:   "место",
			HomeVal: hRank,
			AwayVal: aRank,
		})
	}

	// 3. Очки
	if fm.HomePoints > 0 || fm.AwayPoints > 0 {
		metrics = append(metrics, copywriter.MatchMetricRow{
			Label:   "очки",
			HomeVal: fmt.Sprintf("%d", fm.HomePoints),
			AwayVal: fmt.Sprintf("%d", fm.AwayPoints),
		})
	}

	// 4. Голы/м
	if hasHomeGoals && hasAwayGoals {
		metrics = append(metrics, copywriter.MatchMetricRow{
			Label:   "голы/м",
			HomeVal: fmt.Sprintf("%.1f", homeGF),
			AwayVal: fmt.Sprintf("%.1f", awayGF),
		})
	}

	// 5. Пропущ/м
	if hasHomeGoals && hasAwayGoals {
		metrics = append(metrics, copywriter.MatchMetricRow{
			Label:   "пропущ/м",
			HomeVal: fmt.Sprintf("%.1f", homeGA),
			AwayVal: fmt.Sprintf("%.1f", awayGA),
		})
	}

	return metrics
}

func getTeamShortCode(name string) string {
	name = strings.TrimSpace(name)
	switch strings.ToLower(name) {
	case "liverpool":
		return "LIV"
	case "manchester city":
		return "MCI"
	case "manchester united":
		return "MUN"
	case "arsenal":
		return "ARS"
	case "chelsea":
		return "CHE"
	case "tottenham hotspur", "tottenham":
		return "TOT"
	case "brentford":
		return "BRE"
	case "aston villa":
		return "AVL"
	case "newcastle united", "newcastle":
		return "NEW"
	case "brighton & hove albion", "brighton":
		return "BHA"
	case "west ham united", "west ham":
		return "WHU"
	case "everton":
		return "EVE"
	case "fulham":
		return "FUL"
	case "crystal palace":
		return "CRY"
	case "wolverhampton wanderers", "wolves":
		return "WOL"
	case "afc bournemouth", "bournemouth":
		return "BOU"
	case "nottingham forest":
		return "NFO"
	case "ipswich town", "ipswich":
		return "IPS"
	case "leicester city", "leicester":
		return "LEI"
	case "southampton":
		return "SOU"
	}
	runes := []rune(name)
	if len(runes) <= 3 {
		return strings.ToUpper(name)
	}
	return strings.ToUpper(string(runes[:3]))
}

func copyFile(src, dst string) error {
	srcClean := filepath.Clean(src)
	dstClean := filepath.Clean(dst)
	if srcClean == dstClean {
		return nil
	}

	srcInfo, err := os.Stat(src)
	if err != nil {
		return err
	}

	if dstInfo, err := os.Stat(dst); err == nil {
		if os.SameFile(srcInfo, dstInfo) {
			return nil
		}
	}

	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	// Атомарная запись через .tmp, чтобы исключить затирание файла в 0 байт
	tmpDst := dst + ".tmp"
	out, err := os.Create(tmpDst)
	if err != nil {
		return err
	}

	if _, err = io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(tmpDst)
		return err
	}
	out.Close()

	return os.Rename(tmpDst, dst)
}

func syncViewerFiles(publicDir string) {
	if publicDir == "" {
		return
	}

	// Если publicDir совпадает с web/viewer или является симлинком на него (Zero-Copy Deployment),
	// копирование не требуется — веб-сервер уже отдает файлы напрямую из web/viewer.
	if absPublic, err := filepath.Abs(publicDir); err == nil {
		if absViewer, vErr := filepath.Abs(filepath.Join("web", "viewer")); vErr == nil {
			realPublic, rErr := filepath.EvalSymlinks(absPublic)
			realViewer, rvErr := filepath.EvalSymlinks(absViewer)
			if rErr == nil && rvErr == nil && realPublic == realViewer {
				return
			}
		}
	}

	viewerDir := filepath.Join(publicDir, "viewer")
	_ = os.MkdirAll(viewerDir, 0755)

	files := []string{"index.html", "app.js", "style.css", "round_data.json", "active_leagues.json", "leaders.json"}
	for _, f := range files {
		src := filepath.Join("web", "viewer", f)
		if _, statErr := os.Stat(src); statErr == nil {
			dst := filepath.Join(viewerDir, f)
			_ = copyFile(src, dst)
			_ = os.Chmod(dst, 0644)
			_ = copyFile(src, filepath.Join(publicDir, f))
			_ = os.Chmod(filepath.Join(publicDir, f), 0644)
		}
	}
	rootIndex := filepath.Join(publicDir, "index.html")
	_ = copyFile(filepath.Join("web", "viewer", "index.html"), rootIndex)
	_ = os.Chmod(rootIndex, 0644)
	_ = copyFile(filepath.Join("web", "viewer", "app.js"), filepath.Join(publicDir, "app.js"))
	_ = os.Chmod(filepath.Join(publicDir, "app.js"), 0644)
	_ = copyFile(filepath.Join("web", "viewer", "style.css"), filepath.Join(publicDir, "style.css"))
	_ = os.Chmod(filepath.Join(publicDir, "style.css"), 0644)

	// Синхронизируем все сгенерированные json-данные туров и лидеров
	dataEntries, err := os.ReadDir(filepath.Join("web", "viewer", "data"))
	if err == nil {
		publicDataDir := filepath.Join(publicDir, "data")
		viewerDataDir := filepath.Join(viewerDir, "data")
		_ = os.MkdirAll(publicDataDir, 0755)
		_ = os.MkdirAll(viewerDataDir, 0755)
		for _, entry := range dataEntries {
			if !entry.IsDir() {
				srcData := filepath.Join("web", "viewer", "data", entry.Name())
				_ = copyFile(srcData, filepath.Join(publicDataDir, entry.Name()))
				_ = copyFile(srcData, filepath.Join(viewerDataDir, entry.Name()))
			}
		}
	}
}

// dispatchCatalog генерирует и выгружает active_leagues.json для Telegram Mini App.
func dispatchCatalog(ctx context.Context, taskData config.TaskData, log *zap.Logger) error {
	pool := db.DBx.PGxPool
	if pool == nil {
		return fmt.Errorf("database pool is not initialized")
	}

	catalog, err := analytics.GetActiveLeagues(ctx, pool)
	if err != nil {
		return fmt.Errorf("GetActiveLeagues: %w", err)
	}
	catalog.UpdatedAt = time.Now().UTC().Format(time.RFC3339)

	catalogJSON, err := json.MarshalIndent(catalog, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal catalog JSON: %w", err)
	}

	// 1. Сохранение локально
	_ = os.MkdirAll("web/viewer", 0755)
	_ = os.WriteFile("web/viewer/active_leagues.json", catalogJSON, 0644)

	// 2. Публичные директории Nginx
	if config.Config.WebApp != nil && config.Config.WebApp.MediaDir != "" {
		publicDir := filepath.Dir(config.Config.WebApp.MediaDir)
		viewerDir := filepath.Join(publicDir, "viewer")
		_ = os.MkdirAll(viewerDir, 0755)
		_ = os.MkdirAll(config.Config.WebApp.MediaDir, 0755)

		_ = os.WriteFile(filepath.Join(publicDir, "active_leagues.json"), catalogJSON, 0644)
		_ = os.WriteFile(filepath.Join(viewerDir, "active_leagues.json"), catalogJSON, 0644)
		_ = os.WriteFile(filepath.Join(config.Config.WebApp.MediaDir, "active_leagues.json"), catalogJSON, 0644)

		syncViewerFiles(publicDir)
	}

	log.Info("active leagues catalog exported successfully",
		zap.Int("total_leagues", catalog.Total),
		zap.Int("categories", len(catalog.Categories)),
	)
	fmt.Printf("✅ Каталог активных турниров обновлен (%d лиг, %d категорий): web/viewer/active_leagues.json\n",
		catalog.Total, len(catalog.Categories))

	return nil
}

// dispatchSyncAll выполняет пакетную генерацию данных (каталог, таблицы, туры, лидеры)
// для ВСЕХ активных лиг из базы данных и синхронизирует их с Telegram Mini App.
func dispatchSyncAll(ctx context.Context, taskData config.TaskData, log *zap.Logger) error {
	pool := db.DBx.PGxPool
	if pool == nil {
		return fmt.Errorf("database pool is not initialized")
	}

	locale := taskData.GetLocale()
	if locale == "" {
		locale = "ru"
	}

	// 1. Каталог активных лиг
	catalog, err := analytics.GetActiveLeagues(ctx, pool)
	if err != nil {
		return fmt.Errorf("GetActiveLeagues: %w", err)
	}
	catalog.UpdatedAt = time.Now().UTC().Format(time.RFC3339)

	catalogJSON, err := json.MarshalIndent(catalog, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal catalog JSON: %w", err)
	}

	_ = os.MkdirAll("web/viewer", 0755)
	_ = os.WriteFile("web/viewer/active_leagues.json", catalogJSON, 0644)

	publicDir := ""
	if config.Config.WebApp != nil && config.Config.WebApp.MediaDir != "" {
		publicDir = filepath.Dir(config.Config.WebApp.MediaDir)
		_ = os.MkdirAll(config.Config.WebApp.MediaDir, 0755)
		_ = os.WriteFile(filepath.Join(publicDir, "active_leagues.json"), catalogJSON, 0644)
		_ = os.WriteFile(filepath.Join(publicDir, "viewer", "active_leagues.json"), catalogJSON, 0644)
		_ = os.WriteFile(filepath.Join(config.Config.WebApp.MediaDir, "active_leagues.json"), catalogJSON, 0644)
	}

	fmt.Printf("🔄 Запуск пакетной генерации актуальных данных для %d активных лиг...\n", len(catalog.Leagues))

	// 2. Синхронизация данных для каждого турнира
	for _, l := range catalog.Leagues {
		fmt.Printf("   ⏳ [%s] (ID: %d, Сезон: %d)...\n", l.DisplayName, l.LeagueID, l.SeasonID)
		if err := syncSingleLeagueData(ctx, pool, l.LeagueID, locale, log); err != nil {
			log.Warn("syncSingleLeagueData failed", zap.Int("league_id", l.LeagueID), zap.Error(err))
			fmt.Printf("   ⚠️  [%s] Ошибка: %v\n", l.DisplayName, err)
		} else {
			fmt.Printf("   ✅ [%s] Данные успешно сгенерированы (тур %s, лидеры)\n", l.DisplayName, l.CurrRound)
		}
	}

	// 3. Синхронизация статики Mini App
	if publicDir != "" {
		syncViewerFiles(publicDir)
	}

	fmt.Printf("\n✨ Пакетная синхронизация завершена! Все %d лиг готовы для работы в Mini App.\n", len(catalog.Leagues))
	return nil
}

func syncSingleLeagueData(ctx context.Context, pool *pgxpool.Pool, leagueID int, locale string, log *zap.Logger) error {
	info, err := analytics.GetLeagueSeasonInfo(ctx, pool, leagueID)
	if err != nil {
		return fmt.Errorf("GetLeagueSeasonInfo: %w", err)
	}
	info.Locale = locale

	publicDir := ""
	mediaDir := ""
	if config.Config.WebApp != nil && config.Config.WebApp.MediaDir != "" {
		mediaDir = config.Config.WebApp.MediaDir
		publicDir = filepath.Dir(mediaDir)
	}

	_ = os.MkdirAll("web/viewer/data", 0755)

	// 1. Лидеры сезона (топ-10)
	leadersData, err := analytics.GetSeasonPlayerLeaders(ctx, pool, &info, 10)
	if err == nil && leadersData != nil {
		if leadersJSON, jErr := json.MarshalIndent(leadersData, "", "  "); jErr == nil {
			_ = os.WriteFile(fmt.Sprintf("web/viewer/data/%d_%d_leaders.json", info.LeagueID, info.SeasonID), leadersJSON, 0644)
			if mediaDir != "" {
				seasonMediaDir := filepath.Join(mediaDir, strconv.Itoa(info.LeagueID), strconv.Itoa(info.SeasonID))
				_ = os.MkdirAll(seasonMediaDir, 0755)
				_ = os.WriteFile(filepath.Join(seasonMediaDir, "leaders.json"), leadersJSON, 0644)
				if publicDir != "" {
					viewerDataDir := filepath.Join(publicDir, "viewer", "data")
					_ = os.MkdirAll(viewerDataDir, 0755)
					_ = os.WriteFile(filepath.Join(viewerDataDir, fmt.Sprintf("%d_%d_leaders.json", info.LeagueID, info.SeasonID)), leadersJSON, 0644)
				}
			}
		}
	} else if err != nil {
		log.Warn("GetSeasonPlayerLeaders warning", zap.Int("league_id", leagueID), zap.Error(err))
	}

	// 2. Актуальная турнирная таблица
	standings, _ := analytics.GetCurrentStandings(ctx, pool, &info)

	// 3. Результаты тура (CurrRoundID)
	if info.CurrRoundID > 0 {
		matches, mErr := analytics.GetRoundResults(ctx, pool, &info)
		if mErr == nil && len(matches) > 0 {
			roundID := matches[0].RoundID
			roundName := matches[0].RoundName
			summary := analytics.ComputeRoundSummary(matches)

			payload := roundExportPayload{
				LeagueID:      info.LeagueID,
				LeagueName:    info.LeagueName,
				SeasonID:      info.SeasonID,
				SeasonName:    info.SeasonName,
				RoundID:       roundID,
				RoundName:     roundName,
				PrevRoundID:   info.PrevRoundID,
				NextRoundID:   info.NextRoundID,
				NextRoundName: info.NextRoundName,
				Summary:       summary,
				Matches:       matches,
				Standings:     standings,
			}
			if pJSON, pErr := json.MarshalIndent(payload, "", "  "); pErr == nil {
				_ = os.WriteFile(fmt.Sprintf("web/viewer/data/%d_%d_%d.json", info.LeagueID, info.SeasonID, roundID), pJSON, 0644)
				if mediaDir != "" {
					mediaRoundDir := filepath.Join(mediaDir, strconv.Itoa(info.LeagueID), strconv.Itoa(info.SeasonID), strconv.Itoa(roundID))
					_ = os.MkdirAll(mediaRoundDir, 0755)
					_ = os.WriteFile(filepath.Join(mediaRoundDir, "round_data.json"), pJSON, 0644)
					if publicDir != "" {
						viewerDataDir := filepath.Join(publicDir, "viewer", "data")
						_ = os.MkdirAll(viewerDataDir, 0755)
						_ = os.WriteFile(filepath.Join(viewerDataDir, fmt.Sprintf("%d_%d_%d.json", info.LeagueID, info.SeasonID, roundID)), pJSON, 0644)
					}
				}
			}
		}
	}

	// 4. Актуальные данные текущего / предстоящего тура (NextRoundID)
	if info.NextRoundID > 0 && info.NextRoundID != info.CurrRoundID {
		nextInfo := info
		nextInfo.CurrRoundID = info.NextRoundID
		nextStandings, sErr := analytics.GetCurrentStandings(ctx, pool, &nextInfo)
		if sErr != nil || len(nextStandings) == 0 {
			nextStandings = standings
		}

		nextMatches, nmErr := analytics.GetRoundResults(ctx, pool, &nextInfo)
		if nmErr == nil && len(nextMatches) > 0 {
			profileCache := make(map[int64]analytics.TeamPreMatchStats)
			for i := range nextMatches {
				m := &nextMatches[i]
				h2h, _ := analytics.GetH2HMatches(ctx, pool, m.TeamHomeID, m.TeamAwayID, info.Locale, 10)
				homeProfile, ok := profileCache[m.TeamHomeID]
				if !ok {
					homeProfile, _ = analytics.GetTeamPreMatchProfile(ctx, pool, m.TeamHomeID, info.SeasonID)
					profileCache[m.TeamHomeID] = homeProfile
				}
				awayProfile, ok := profileCache[m.TeamAwayID]
				if !ok {
					awayProfile, _ = analytics.GetTeamPreMatchProfile(ctx, pool, m.TeamAwayID, info.SeasonID)
					profileCache[m.TeamAwayID] = awayProfile
				}
				m.H2H = &h2h
				m.PreMatchStats = &analytics.PreMatchStatsComparison{
					Home: homeProfile,
					Away: awayProfile,
				}
			}

			summary := analytics.ComputeRoundSummary(nextMatches)
			roundName := info.NextRoundName
			if nextMatches[0].RoundName != "" {
				roundName = nextMatches[0].RoundName
			}

			payload := roundExportPayload{
				LeagueID:      info.LeagueID,
				LeagueName:    info.LeagueName,
				SeasonID:      info.SeasonID,
				SeasonName:    info.SeasonName,
				RoundID:       info.NextRoundID,
				RoundName:     roundName,
				PrevRoundID:   info.CurrRoundID,
				NextRoundID:   info.NextRoundID,
				NextRoundName: info.NextRoundName,
				Summary:       summary,
				Matches:       nextMatches,
				Standings:     nextStandings,
			}
			if pJSON, pErr := json.MarshalIndent(payload, "", "  "); pErr == nil {
				_ = os.WriteFile(fmt.Sprintf("web/viewer/data/%d_%d_%d.json", info.LeagueID, info.SeasonID, info.NextRoundID), pJSON, 0644)
				if mediaDir != "" {
					mediaRoundDir := filepath.Join(mediaDir, strconv.Itoa(info.LeagueID), strconv.Itoa(info.SeasonID), strconv.Itoa(info.NextRoundID))
					_ = os.MkdirAll(mediaRoundDir, 0755)
					_ = os.WriteFile(filepath.Join(mediaRoundDir, "round_data.json"), pJSON, 0644)
					if publicDir != "" {
						viewerDataDir := filepath.Join(publicDir, "viewer", "data")
						_ = os.MkdirAll(viewerDataDir, 0755)
						_ = os.WriteFile(filepath.Join(viewerDataDir, fmt.Sprintf("%d_%d_%d.json", info.LeagueID, info.SeasonID, info.NextRoundID)), pJSON, 0644)
					}
				}
			}
		}
	}

	return nil
}

// dispatchLeaders формирует аналитику лидеров сезона, экспортирует leaders.json для Mini App,
// рендерит инфографику 1920px и публикует пост в Telegram.
func dispatchLeaders(ctx context.Context, taskData config.TaskData, log *zap.Logger) error {
	pool := db.DBx.PGxPool
	if pool == nil {
		return fmt.Errorf("database pool is not initialized")
	}

	style := strings.ToLower(strings.TrimSpace(taskData.GetStyle()))
	if style == "euro" {
		return dispatchLeadersEuro(ctx, taskData, log)
	}

	leagueID := taskData.GetLeagueId()
	if leagueID == 0 {
		// Вариант А: Медиа-альбом лидеров Топ-5 лиг Европы
		return dispatchLeadersAlbum(ctx, taskData, log)
	}

	info, err := analytics.GetLeagueSeasonInfo(ctx, pool, leagueID)
	if err != nil {
		return fmt.Errorf("GetLeagueSeasonInfo: %w", err)
	}
	info.Locale = taskData.GetLocale()

	// 1. Расчёт всех категорий лидеров сезона (топ-10)
	leadersData, err := analytics.GetSeasonPlayerLeaders(ctx, pool, &info, 10)
	if err != nil {
		return fmt.Errorf("GetSeasonPlayerLeaders: %w", err)
	}

	// 2. Экспорт leaders.json для Mini App
	leadersJSON, err := json.MarshalIndent(leadersData, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal leaders JSON: %w", err)
	}

	_ = os.MkdirAll("web/viewer/data", 0755)
	_ = os.WriteFile("web/viewer/leaders.json", leadersJSON, 0644)
	_ = os.WriteFile(fmt.Sprintf("web/viewer/data/%d_%d_leaders.json", info.LeagueID, info.SeasonID), leadersJSON, 0644)

	// Публичные директории WebApp
	if config.Config.WebApp != nil && config.Config.WebApp.MediaDir != "" {
		publicDir := filepath.Dir(config.Config.WebApp.MediaDir)
		viewerDir := filepath.Join(publicDir, "viewer")
		viewerDataDir := filepath.Join(viewerDir, "data")
		_ = os.MkdirAll(viewerDataDir, 0755)

		_ = os.WriteFile(filepath.Join(publicDir, "leaders.json"), leadersJSON, 0644)
		_ = os.WriteFile(filepath.Join(viewerDir, "leaders.json"), leadersJSON, 0644)
		_ = os.WriteFile(filepath.Join(viewerDataDir, fmt.Sprintf("%d_%d_leaders.json", info.LeagueID, info.SeasonID)), leadersJSON, 0644)

		seasonMediaDir := filepath.Join(config.Config.WebApp.MediaDir, strconv.Itoa(info.LeagueID), strconv.Itoa(info.SeasonID))
		_ = os.MkdirAll(seasonMediaDir, 0755)
		_ = os.WriteFile(filepath.Join(seasonMediaDir, "leaders.json"), leadersJSON, 0644)

		syncViewerFiles(publicDir)
	}

	// 3. Рендеринг инфографики лидеров в PNG
	vm := viewmodel.BuildLeadersViewModel(leadersData)
	templatePath := filepath.Join("template", "leaders_template.html")

	outputPath := taskData.GetOutput()
	if outputPath == "" {
		outputPath = "leaders.png"
	}

	log.Info("rendering leaders PNG", zap.String("output", outputPath))
	if err := renderer.RenderLeadersPNG(vm, templatePath, outputPath); err != nil {
		log.Warn("RenderLeadersPNG failed, proceeding with text", zap.Error(err))
	} else {
		log.Info("leaders PNG rendered successfully", zap.String("file", outputPath))
		if imgData, rErr := os.ReadFile(outputPath); rErr == nil {
			_ = os.WriteFile("web/viewer/leaders.png", imgData, 0644)
			if config.Config.WebApp != nil && config.Config.WebApp.MediaDir != "" {
				publicDir := filepath.Dir(config.Config.WebApp.MediaDir)
				seasonMediaDir := filepath.Join(config.Config.WebApp.MediaDir, strconv.Itoa(info.LeagueID), strconv.Itoa(info.SeasonID))
				_ = os.MkdirAll(seasonMediaDir, 0755)
				_ = os.WriteFile(filepath.Join(seasonMediaDir, "leaders.png"), imgData, 0644)
				_ = os.WriteFile(filepath.Join(publicDir, "viewer", "leaders.png"), imgData, 0644)
			}
		}
	}

	// 4. Формирование текста поста Telegram
	botUser := "football_data_lab_bot"
	shortName := "data_lab"
	baseURL := "https://t.me/football_data_lab_bot/data_lab"
	if config.Config.WebApp != nil {
		if config.Config.WebApp.BotUsername != "" {
			botUser = config.Config.WebApp.BotUsername
		}
		if config.Config.WebApp.BotShortName != "" {
			shortName = config.Config.WebApp.BotShortName
		}
		if config.Config.WebApp.BaseURL != "" {
			baseURL = config.Config.WebApp.BaseURL
		}
	}

	postCfg := copywriter.LeagueLeadersPostConfig{
		LeagueName:   info.LeagueName,
		SeasonName:   info.SeasonName,
		LeagueID:     info.LeagueID,
		SeasonID:     info.SeasonID,
		BotUsername:  botUser,
		BotShortName: shortName,
		BaseURL:      baseURL,
	}

	leadersURL := fmt.Sprintf("https://t.me/%s/%s?startapp=%d_leaders", botUser, shortName, info.LeagueID)
	tableURL := fmt.Sprintf("https://t.me/%s/%s?startapp=%d_table", botUser, shortName, info.LeagueID)

	postText := copywriter.GenerateLeadersHTMLPost(postCfg, leadersData)
	postText = fmt.Sprintf("%s\n\n<a href=\"%s\">Все лидеры</a> · <a href=\"%s\">Турнирная таблица</a>", postText, leadersURL, tableURL)

	if !taskData.GetPublish() {
		fmt.Printf("\n=== [Dry Run] Текст лидеров турнира (%s) ===\n\n%s\n\n", info.LeagueName, postText)
		return nil
	}

	// 5. Публикация в Telegram
	tg := config.Config.TG
	if tg == nil || tg.BotToken == "" || tg.ChannelID == "" {
		return fmt.Errorf("telegram configuration missing (BotToken or ChannelID is empty)")
	}

	channelID, _ := strconv.ParseInt(tg.ChannelID, 10, 64)
	storage := getStorage(ctx)

	// Проверка идемпотентности: защита от дубликатов
	if storage != nil && !taskData.GetForce() {
		already, err := storage.IsAlreadyPublished(ctx, channelID, PubTypeLeaders, info.LeagueID, info.SeasonID)
		if err == nil && already {
			log.Info("leaders already published, skipping duplicate publication (use -force to override)",
				zap.String("type", string(PubTypeLeaders)),
				zap.Int("league_id", info.LeagueID),
				zap.Int("season_id", info.SeasonID),
			)
			fmt.Printf("ℹ️ Лидеры турнира (лига %d, сезон %d) уже были опубликованы в канале %s. Для повторной отправки укажите флаг -force\n", info.LeagueID, info.SeasonID, tg.ChannelID)
			return nil
		}
	}

	var keyboard *InlineKeyboardMarkup = nil

	pubCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	log.Info("publishing leaders infographic to telegram",
		zap.String("channel", tg.ChannelID),
		zap.String("league", info.LeagueName),
		zap.String("season", info.SeasonName),
	)

	msgID, pubErr := SendPhotoWithKeyboard(pubCtx, tg.BotToken, tg.ChannelID, postText, outputPath, keyboard)
	if pubErr != nil {
		return fmt.Errorf("SendPhotoWithKeyboard failed: %w", pubErr)
	}

	log.Info("leaders infographic published successfully",
		zap.String("channel", tg.ChannelID),
		zap.Int64("message_id", msgID),
	)
	fmt.Printf("✅ Лидеры сезона опубликованы в Telegram (%s)! Message ID: %d\n", tg.ChannelID, msgID)

	// Сохранение в БД
	if storage != nil {
		pub := &Publication{
			ChannelID:       channelID,
			MessageID:       &msgID,
			PublicationType: PubTypeLeaders,
			LeagueID:        &info.LeagueID,
			SeasonID:        &info.SeasonID,
			Title:           fmt.Sprintf("%s — Лидеры сезона %s", info.LeagueName, info.SeasonName),
			TextContent:     postText,
			MediaURL:        outputPath,
			MediaType:       MediaTypePhoto,
			Status:          StatusPublished,
		}
		if _, saveErr := storage.Create(ctx, pub); saveErr != nil {
			log.Warn("failed to record publication to database", zap.Error(saveErr))
		}
	}

	return nil
}

// dispatchLeadersAlbum формирует инфографику лидеров сезона для всех активных топ-лиг (Топ-5)
// и публикует их медиа-альбомом (MediaGroup) в Telegram (Вариант А).
func dispatchLeadersAlbum(ctx context.Context, taskData config.TaskData, log *zap.Logger) error {
	pool := db.DBx.PGxPool
	if pool == nil {
		return fmt.Errorf("database pool is not initialized")
	}

	catalog, err := analytics.GetActiveLeagues(ctx, pool)
	if err != nil {
		return fmt.Errorf("GetActiveLeagues: %w", err)
	}

	// Топ-5 европейских чемпионатов в порядке приоритета: АПЛ, Ла Лига, Бундеслига, Серия А, Лига 1
	targetLeagues := []int{8, 564, 82, 384, 301}
	leagueMap := make(map[int]analytics.ActiveLeagueItem)
	for _, l := range catalog.Leagues {
		leagueMap[l.LeagueID] = l
	}

	var imagePaths []string
	var summaryRows []string
	var miniAppLinks []string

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

	for _, lid := range targetLeagues {
		lItem, exists := leagueMap[lid]
		if !exists {
			continue
		}

		info, lErr := analytics.GetLeagueSeasonInfo(ctx, pool, lid)
		if lErr != nil {
			log.Warn("GetLeagueSeasonInfo failed", zap.Int("league_id", lid), zap.Error(lErr))
			continue
		}
		info.Locale = taskData.GetLocale()

		leadersData, lDataErr := analytics.GetSeasonPlayerLeaders(ctx, pool, &info, 10)
		if lDataErr != nil || leadersData == nil {
			log.Warn("GetSeasonPlayerLeaders failed", zap.Int("league_id", lid), zap.Error(lDataErr))
			continue
		}

		// 1. Экспорт leaders.json для Mini App
		if leadersJSON, jErr := json.MarshalIndent(leadersData, "", "  "); jErr == nil {
			_ = os.MkdirAll("web/viewer/data", 0755)
			_ = os.WriteFile(fmt.Sprintf("web/viewer/data/%d_%d_leaders.json", info.LeagueID, info.SeasonID), leadersJSON, 0644)
			if config.Config.WebApp != nil && config.Config.WebApp.MediaDir != "" {
				publicDir := filepath.Dir(config.Config.WebApp.MediaDir)
				seasonMediaDir := filepath.Join(config.Config.WebApp.MediaDir, strconv.Itoa(info.LeagueID), strconv.Itoa(info.SeasonID))
				_ = os.MkdirAll(seasonMediaDir, 0755)
				_ = os.WriteFile(filepath.Join(seasonMediaDir, "leaders.json"), leadersJSON, 0644)
				viewerDataDir := filepath.Join(publicDir, "viewer", "data")
				_ = os.MkdirAll(viewerDataDir, 0755)
				_ = os.WriteFile(filepath.Join(viewerDataDir, fmt.Sprintf("%d_%d_leaders.json", info.LeagueID, info.SeasonID)), leadersJSON, 0644)
			}
		}

		// 2. Рендеринг PNG инфографики 1920x1080
		vm := viewmodel.BuildLeadersViewModel(leadersData)
		tmplPath := filepath.Join("template", "leaders_template.html")
		imgPath := fmt.Sprintf("leaders_%d.png", lid)

		if rErr := renderer.RenderLeadersPNG(vm, tmplPath, imgPath); rErr != nil {
			log.Warn("RenderLeadersPNG failed for league", zap.Int("league_id", lid), zap.Error(rErr))
		} else {
			imagePaths = append(imagePaths, imgPath)
			if imgData, readErr := os.ReadFile(imgPath); readErr == nil {
				_ = os.WriteFile(fmt.Sprintf("web/viewer/leaders_%d.png", lid), imgData, 0644)
				if config.Config.WebApp != nil && config.Config.WebApp.MediaDir != "" {
					publicDir := filepath.Dir(config.Config.WebApp.MediaDir)
					seasonMediaDir := filepath.Join(config.Config.WebApp.MediaDir, strconv.Itoa(info.LeagueID), strconv.Itoa(info.SeasonID))
					_ = os.MkdirAll(seasonMediaDir, 0755)
					_ = os.WriteFile(filepath.Join(seasonMediaDir, "leaders.png"), imgData, 0644)
					_ = os.WriteFile(filepath.Join(publicDir, "viewer", fmt.Sprintf("leaders_%d.png", lid)), imgData, 0644)
				}
			}
		}

		// Формируем строчку для подписи
		topScorer := "—"
		if len(leadersData.TopScorers) > 0 {
			ts := leadersData.TopScorers[0]
			topScorer = fmt.Sprintf("<b>%s</b> (%s) — <b>%d</b> ⚽", ts.PlayerName, ts.TeamCode, ts.PrimaryVal)
		}
		summaryRows = append(summaryRows, fmt.Sprintf("%s <b>%s:</b> %s", lItem.CountryFlag, lItem.DisplayName, topScorer))

		miniAppLinks = append(miniAppLinks, fmt.Sprintf("<a href=\"https://t.me/%s/%s?startapp=%d_leaders\">%s</a>", botUser, shortName, lid, lItem.DisplayName))
	}

	if len(imagePaths) == 0 {
		return fmt.Errorf("no leader infographics could be rendered")
	}

	// 3. Формирование единой подписи альбома
	var caption strings.Builder
	caption.WriteString("👑 <b>ЛИДЕРЫ СЕЗОНА • ТОП-5 ЛИГ ЕВРОПЫ</b>\n")
	caption.WriteString("<i>Главные бомбардиры и индивидуальная статистика</i>\n\n")
	for _, row := range summaryRows {
		caption.WriteString(row + "\n")
	}
	caption.WriteString("\n📊 <b>Все лидеры в Mini App:</b>\n")
	caption.WriteString(strings.Join(miniAppLinks, " · "))

	if !taskData.GetPublish() {
		fmt.Printf("\n=== [Dry Run] Альбом лидеров Топ-5 лиг (%d карточек) ===\n%s\n\n", len(imagePaths), caption.String())
		return nil
	}

	tg := config.Config.TG
	if tg == nil || tg.BotToken == "" || tg.ChannelID == "" {
		return fmt.Errorf("telegram configuration missing (BotToken or ChannelID is empty)")
	}

	channelID, _ := strconv.ParseInt(tg.ChannelID, 10, 64)
	storage := getStorage(ctx)

	// Проверка идемпотентности альбома
	if storage != nil && !taskData.GetForce() {
		already, err := storage.IsAlreadyPublished(ctx, channelID, PubTypeLeaders, 0, 0)
		if err == nil && already {
			log.Info("leaders album already published, skipping duplicate (use -force to override)")
			fmt.Printf("ℹ️ Альбом лидеров сезона уже опубликован в %s. Для повторной публикации укажите -force\n", tg.ChannelID)
			return nil
		}
	}

	pubCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	fmt.Printf("📤 Отправка медиа-альбома лидеров (%d лиг) в Telegram %s...\n", len(imagePaths), tg.ChannelID)
	msgIDs, err := SendMediaGroup(pubCtx, tg.BotToken, tg.ChannelID, imagePaths, caption.String())
	if err != nil {
		return fmt.Errorf("SendMediaGroup failed: %w", err)
	}

	fmt.Printf("✅ Альбом лидеров сезона успешно опубликован (сообщений: %d, первое ID=%d)!\n", len(msgIDs), msgIDs[0])

	if storage != nil && len(msgIDs) > 0 {
		pub := &Publication{
			ChannelID:       channelID,
			MessageID:       &msgIDs[0],
			PublicationType: PubTypeLeaders,
			Title:           "Лидеры сезона • Топ-5 лиг Европы (Альбом)",
			TextContent:     caption.String(),
			MediaURL:        imagePaths[0],
			MediaType:       MediaTypePhoto,
			Status:          StatusPublished,
		}
		if _, saveErr := storage.Create(ctx, pub); saveErr != nil {
			log.Warn("failed to record album publication to database", zap.Error(saveErr))
		}
	}

	return nil
}

// dispatchLeadersEuro формирует сводный пан-европейский топ бомбардиров и ассистентов (Вариант Б).
// EuroScorerItem описывает строку игрока в сводном рейтинге «Золотая бутса Европы».
type EuroScorerItem struct {
	PlayerName  string
	TeamCode    string
	LeagueName  string
	CountryFlag string
	Goals       int
	Assists     int
}

func shortenPlayerName(name string) string {
	clean := strings.TrimSpace(strings.ReplaceAll(name, "\u00a0", " "))
	parts := strings.Fields(clean)
	if len(parts) >= 3 && len([]rune(clean)) > 20 {
		return parts[0] + " " + parts[1]
	}
	return clean
}

// BuildLeadersEuroRichPayload строит нативную таблицу Telegram (Bot API 10.1+)
// для сводного рейтинга бомбардиров Топ-5 чемпионатов Европы («Золотая бутса»).
func BuildLeadersEuroRichPayload(top10 []EuroScorerItem) RichMessagePayload {
	var blocks []RichBlock

	blocks = append(blocks, RichBlock{
		Type: "heading",
		Size: 3,
		Text: "🇪🇺 ЗОЛОТАЯ БУТСА • ТОП БОМБАРДИРОВ ЕВРОПЫ",
	})
	blocks = append(blocks, RichBlock{
		Type: "heading",
		Size: 4,
		Text: "⚽ СВОДНАЯ ТАБЛИЦА СНАЙПЕРОВ ТОП-5 ЛИГ",
	})

	var cells [][]RichBlockTableCell
	cells = append(cells, []RichBlockTableCell{
		{Text: "#", IsHeader: true, Align: "center"},
		{Text: "Игрок", IsHeader: true, Align: "left"},
		{Text: "Клуб", IsHeader: true, Align: "left"},
		{Text: "Голы", IsHeader: true, Align: "center"},
		{Text: "Пасы", IsHeader: true, Align: "center"},
	})

	for i, s := range top10 {
		rankLabel := strconv.Itoa(i + 1)
		switch i {
		case 0:
			rankLabel = "🥇"
		case 1:
			rankLabel = "🥈"
		case 2:
			rankLabel = "🥉"
		}
		clubLabel := strings.TrimSpace(fmt.Sprintf("%s %s", s.CountryFlag, s.TeamCode))
		cells = append(cells, []RichBlockTableCell{
			{Text: rankLabel, Align: "center", IsHeader: i < 3},
			{Text: shortenPlayerName(s.PlayerName), Align: "left"},
			{Text: clubLabel, Align: "left"},
			{Text: strconv.Itoa(s.Goals), Align: "center", IsHeader: true},
			{Text: strconv.Itoa(s.Assists), Align: "center"},
		})
	}

	blocks = append(blocks, RichBlock{
		Type:       "table",
		IsBordered: true,
		IsStriped:  true,
		IsCompact:  true,
		Cells:      cells,
	})

	return RichMessagePayload{Blocks: blocks}
}

func dispatchLeadersEuro(ctx context.Context, taskData config.TaskData, log *zap.Logger) error {
	pool := db.DBx.PGxPool
	if pool == nil {
		return fmt.Errorf("database pool is not initialized")
	}

	catalog, err := analytics.GetActiveLeagues(ctx, pool)
	if err != nil {
		return fmt.Errorf("GetActiveLeagues: %w", err)
	}

	targetLeagues := []int{8, 564, 82, 384, 301}
	leagueMap := make(map[int]analytics.ActiveLeagueItem)
	for _, l := range catalog.Leagues {
		leagueMap[l.LeagueID] = l
	}

	var allScorers []EuroScorerItem

	for _, lid := range targetLeagues {
		lItem, exists := leagueMap[lid]
		if !exists {
			continue
		}

		info, lErr := analytics.GetLeagueSeasonInfo(ctx, pool, lid)
		if lErr != nil {
			continue
		}
		info.Locale = taskData.GetLocale()

		data, dErr := analytics.GetSeasonPlayerLeaders(ctx, pool, &info, 10)
		if dErr != nil || data == nil {
			continue
		}

		for _, p := range data.TopScorers {
			allScorers = append(allScorers, EuroScorerItem{
				PlayerName:  p.PlayerName,
				TeamCode:    p.TeamCode,
				LeagueName:  lItem.DisplayName,
				CountryFlag: lItem.CountryFlag,
				Goals:       p.PrimaryVal,
				Assists:     p.SecondaryVal,
			})
		}
	}

	if len(allScorers) == 0 {
		return fmt.Errorf("no scorers data found across European leagues")
	}

	// Сортируем снайперов по убыванию голов
	sort.Slice(allScorers, func(i, j int) bool {
		if allScorers[i].Goals == allScorers[j].Goals {
			return allScorers[i].Assists > allScorers[j].Assists
		}
		return allScorers[i].Goals > allScorers[j].Goals
	})

	// Оставляем уникальных игроков топ-10
	var top10Scorers []EuroScorerItem
	seen := make(map[string]bool)
	for _, s := range allScorers {
		if !seen[s.PlayerName] {
			top10Scorers = append(top10Scorers, s)
			seen[s.PlayerName] = true
			if len(top10Scorers) == 10 {
				break
			}
		}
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

	var b strings.Builder
	b.WriteString("🇪🇺 <b>ЗОЛОТАЯ БУТСА • ТОП БОМБАРДИРОВ ЕВРОПЫ</b>\n")
	b.WriteString("<i>Сводная таблица снайперов Топ-5 чемпионатов Европы</i>\n\n")

	for i, s := range top10Scorers {
		med := fmt.Sprintf("%d.", i+1)
		if i == 0 {
			med = "🥇"
		} else if i == 1 {
			med = "🥈"
		} else if i == 2 {
			med = "🥉"
		}
		b.WriteString(fmt.Sprintf("%s <b>%s</b> (%s %s) — <b>%d</b> ⚽ <i>(пас: %d)</i>\n", med, s.PlayerName, s.CountryFlag, s.TeamCode, s.Goals, s.Assists))
	}

	b.WriteString("\n📊 <b>Интерактивная статистика в Mini App:</b>\n")
	b.WriteString(fmt.Sprintf("<a href=\"https://t.me/%s/%s?startapp=all_leaders\">Все лидеры Европы</a>", botUser, shortName))

	postText := b.String()
	richPayload := BuildLeadersEuroRichPayload(top10Scorers)

	if !taskData.GetPublish() {
		fmt.Printf("\n=== [Dry Run] Сводный топ Европы (Нативная таблица: %d блоков) ===\n%s\n\n", len(richPayload.Blocks), postText)
		return nil
	}

	tg := config.Config.TG
	if tg == nil || tg.BotToken == "" || tg.ChannelID == "" {
		return fmt.Errorf("telegram configuration missing (BotToken or ChannelID is empty)")
	}

	pubCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var keyboard *InlineKeyboardMarkup = nil
	msgID, err := SendRichMessage(pubCtx, tg.BotToken, tg.ChannelID, richPayload, keyboard)
	if err != nil {
		log.Warn("SendRichMessage failed for leadersEuro, falling back to HTML text", zap.Error(err))
		msgID, err = SendTextMessageWithKeyboardAndPreview(pubCtx, tg.BotToken, tg.ChannelID, postText, keyboard, &LinkPreviewOptions{IsDisabled: true})
		if err != nil {
			return fmt.Errorf("SendTextMessage failed: %w", err)
		}
	}

	fmt.Printf("✅ Сводный топ бомбардиров Европы опубликован в табличном формате (Message ID: %d)!\n", msgID)
	return nil
}

// dispatchDeleteMessages удаляет указанные через -fixturesId (через запятую) message_id в Telegram-канале
// и переводит соответствующие записи в telegram_publications в статус 'cancelled'.
func dispatchDeleteMessages(ctx context.Context, taskData config.TaskData, log *zap.Logger) error {
	rawIDs := strings.TrimSpace(taskData.GetFixtureId())
	if rawIDs == "" {
		return fmt.Errorf("pass comma-separated Telegram message IDs via -fixturesId (e.g. -fixturesId 387,403,405)")
	}

	tg := config.Config.TG
	if taskData.GetPublish() && (tg == nil || tg.BotToken == "" || tg.ChannelID == "") {
		return fmt.Errorf("telegram configuration missing")
	}

	pool := db.DBx.PGxPool
	for _, part := range strings.Split(rawIDs, ",") {
		idStr := strings.TrimSpace(part)
		if idStr == "" {
			continue
		}
		msgID, err := strconv.ParseInt(idStr, 10, 64)
		if err != nil || msgID <= 0 {
			continue
		}
		if !taskData.GetPublish() {
			fmt.Printf("ℹ️ [Dry Run] Удаление Message ID %d пропущено (-publish=false)\n", msgID)
			continue
		}
		if err := DeleteMessage(ctx, tg.BotToken, tg.ChannelID, msgID); err != nil {
			log.Warn("failed to delete telegram message", zap.Int64("message_id", msgID), zap.Error(err))
			fmt.Printf("⚠️ Не удалось удалить Message ID %d: %v\n", msgID, err)
		} else {
			fmt.Printf("🗑️ Сообщение Message ID %d удалено из Telegram\n", msgID)
		}
		if pool != nil {
			_, _ = pool.Exec(ctx, "UPDATE telegram_publications SET status = 'cancelled', updated_at = NOW() WHERE message_id = $1", msgID)
		}
	}
	return nil
}

// dispatchRecalculateStreaks выполняет ручной или автоматический перерасчёт серий в БД.
func dispatchRecalculateStreaks(ctx context.Context, taskData config.TaskData, log *zap.Logger) error {
	pool := db.DBx.PGxPool
	if pool == nil {
		return fmt.Errorf("database pool is not initialized")
	}

	filter := buildStreaksFilterFromTaskData(taskData)

	log.Info("recalculating streaks",
		zap.Int("league_id", filter.LeagueID),
		zap.Int("season_id", filter.SeasonID),
		zap.Int64("team_id", filter.TeamID),
		zap.Int("coach_id", filter.CoachID),
		zap.String("locale", filter.Locale),
	)

	streaks, err := analytics.ComputeAndSaveTeamStreaks(ctx, pool, filter)
	if err != nil {
		return fmt.Errorf("ComputeAndSaveTeamStreaks: %w", err)
	}

	fmt.Printf("✅ Перерасчёт завершён успешно! Найдено и сохранено серий: %d\n", len(streaks))
	for i, s := range streaks {
		if i >= 10 {
			fmt.Printf("... и ещё %d серий\n", len(streaks)-10)
			break
		}
		recordMarker := ""
		if s.IsRecordLeague {
			recordMarker = " [🔥 ЛУЧШАЯ СЕРИЯ ЛИГИ]"
		} else if s.IsRecordClub {
			recordMarker = " [⭐ ЛУЧШАЯ СЕРИЯ КЛУБА]"
		}
		fmt.Printf("  • %s (%s): %d матчей — %s%s\n", s.EntityName, s.ScopeName, s.Length, s.StreakTypeName, recordMarker)
	}

	return nil
}

// PublishedFactHistoryItem хранит метаданные ранее опубликованной карточки серии для дедупликации и ротации.
type PublishedFactHistoryItem struct {
	LeagueID     int
	EntityID     int64
	StreakType   string
	Length       int
	EndFixtureID int64
	PublishedAt  time.Time
}

// IsPublishableStreak проверяет, достаточно ли значима серия для отдельного поста в канале.
func IsPublishableStreak(rec analytics.StreakRecord) bool {
	// В чемпионате (scope = league) серии наиболее показательны; отсекаем слишком старые серии (> 14 дней без матчей)
	if !rec.EndDate.IsZero() && time.Since(rec.EndDate) > 14*24*time.Hour {
		return false
	}
	switch rec.StreakType {
	case analytics.StreakTypeTeamWin, analytics.StreakTypeCoachWin:
		return rec.Length >= 5
	case analytics.StreakTypeTeamUnbeaten, analytics.StreakTypeCoachUnbeaten:
		return rec.Length >= 8
	case analytics.StreakTypeTeamCleanSheet:
		return rec.Length >= 4
	case analytics.StreakTypeTeamScoring:
		return rec.Length >= 9
	case analytics.StreakTypeTeamNoWin:
		return rec.Length >= 8
	default:
		return rec.Length >= 6
	}
}

const factEntityCooldown = 7 * 24 * time.Hour

// SelectBestStreakCandidate выбирает лучшую живую серию из всех активных лиг:
// 1) Полностью исключает команды, чей последний матч серии (EndFixtureID) уже выходил в карточке (нет новых матчей);
// 2) Вводит 3 уровня приоритета (Tier 1 -> Tier 2 -> Tier 3):
//    - Tier 1: свежие клубы (не выходившие в facts за последние 7 дней) с новой, ранее не публиковавшейся серией;
//    - Tier 2: клубы вне 7-дневного кулдауна с продолжением ранее публиковавшейся серии;
//    - Tier 3: клубы внутри 7-дневного кулдауна, успевшие сыграть новый матч (выбираются только если в других клубах/лигах нет кандидатов Tier 1–2).
func SelectBestStreakCandidate(
	candidates []analytics.StreakRecord,
	history []PublishedFactHistoryItem,
	requireQualityThreshold bool,
) (*analytics.StreakRecord, bool) {
	now := time.Now()
	lastPublishedLeague := 0
	secondLastLeague := 0
	if len(history) > 0 {
		lastPublishedLeague = history[0].LeagueID
	}
	if len(history) > 1 {
		secondLastLeague = history[1].LeagueID
	}

	var bestRec *analytics.StreakRecord
	bestTier := 99
	bestEffectiveScore := -1e9

	// Избегаем выбора двух разных скоупов одной и той же команды в рамках одного прохода (предпочитаем scope = "league")
	seenEntityInPass := make(map[int64]bool)

	for i := range candidates {
		rec := candidates[i]
		if requireQualityThreshold && !IsPublishableStreak(rec) {
			continue
		}

		endFixID := int64(0)
		if rec.EndFixtureID != nil {
			endFixID = *rec.EndFixtureID
		}

		// 1. Если мы уже выпускали карточку по этой команде на ЭТОМ ЖЕ последнем матче (новых игр не было) — пропускаем!
		alreadySameMatch := false
		wasSameStreakPublished := false
		inCooldown7d := false
		for _, h := range history {
			if h.EntityID == rec.EntityID && endFixID > 0 && h.EndFixtureID == endFixID {
				alreadySameMatch = true
				break
			}
			if h.EntityID == rec.EntityID && !h.PublishedAt.IsZero() && now.Sub(h.PublishedAt) < factEntityCooldown {
				inCooldown7d = true
			}
			if h.EntityID == rec.EntityID && h.StreakType == rec.StreakType {
				wasSameStreakPublished = true
			}
		}
		if alreadySameMatch {
			continue
		}

		if seenEntityInPass[rec.EntityID] && rec.Scope != analytics.StreakScopeLeague {
			continue
		}
		if rec.Scope == analytics.StreakScopeLeague {
			seenEntityInPass[rec.EntityID] = true
		}

		tier := 1
		if inCooldown7d {
			tier = 3
		} else if wasSameStreakPublished {
			tier = 2
		}

		effScore := rec.InterestScore
		if effScore <= 0 {
			effScore = float64(rec.Length) * 2.0
		}

		// Приоритет основному скоупу чемпионата ("league") перед частными домашними/выездными сериями
		if rec.Scope == analytics.StreakScopeLeague {
			effScore += 6.0
		}

		// Ротация лиг: бонус чемпионатам, которые не выходили в последних двух выпусках facts
		if lastPublishedLeague > 0 && rec.LeagueID != lastPublishedLeague {
			effScore += 6.0
			if secondLastLeague > 0 && rec.LeagueID != secondLastLeague {
				effScore += 3.0
			}
		}

		if bestRec == nil || tier < bestTier || (tier == bestTier && effScore > bestEffectiveScore) {
			cp := rec
			bestRec = &cp
			bestTier = tier
			bestEffectiveScore = effScore
		}
	}

	if bestRec == nil {
		return nil, false
	}
	return bestRec, true
}

func loadRecentPublishedFactsHistory(ctx context.Context, pool *pgxpool.Pool, channelID int64) []PublishedFactHistoryItem {
	if pool == nil || channelID == 0 {
		return nil
	}
	rows, err := pool.Query(ctx, `
		SELECT COALESCE(league_id, 0),
		       COALESCE(fixture_id, 0),
		       COALESCE(metadata, '{}'::jsonb),
		       COALESCE(published_at, created_at)
		FROM telegram_publications
		WHERE channel_id = $1
		  AND publication_type = 'facts'
		  AND status = 'published'
		  AND created_at >= NOW() - INTERVAL '45 days'
		ORDER BY created_at DESC
		LIMIT 60
	`, channelID)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var history []PublishedFactHistoryItem
	for rows.Next() {
		var lID, fixID int
		var metaRaw []byte
		var pubAt time.Time
		if sErr := rows.Scan(&lID, &fixID, &metaRaw, &pubAt); sErr != nil {
			continue
		}
		var meta struct {
			EntityID     int64  `json:"entity_id"`
			StreakType   string `json:"streak_type"`
			Length       int    `json:"length"`
			EndFixtureID int64  `json:"end_fixture_id"`
		}
		_ = json.Unmarshal(metaRaw, &meta)
		if meta.EndFixtureID == 0 && fixID > 0 {
			meta.EndFixtureID = int64(fixID)
		}
		if meta.EntityID > 0 {
			history = append(history, PublishedFactHistoryItem{
				LeagueID:     lID,
				EntityID:     meta.EntityID,
				StreakType:   meta.StreakType,
				Length:       meta.Length,
				EndFixtureID: meta.EndFixtureID,
				PublishedAt:  pubAt,
			})
		}
	}
	return history
}

// BuildFactRichPayload строит нативную таблицу Telegram (Bot API 10.1+) для рубрики «Факты и серии»:
// заголовок серии + 4-колоночная таблица хронологии матчей + 2-колоночная сводка статистики.
func BuildFactRichPayload(rec analytics.StreakRecord) RichMessagePayload {
	var blocks []RichBlock

	_, flag := analytics.GetLeagueNameAndFlag(rec.LeagueID)
	icon := rec.StreakTypeIcon
	if icon == "" {
		icon = "🔥"
	}

	var titleText string
	switch rec.StreakType {
	case analytics.StreakTypeTeamWin, analytics.StreakTypeCoachWin:
		titleText = fmt.Sprintf("%d ПОБЕД ПОДРЯД", rec.Length)
	case analytics.StreakTypeTeamUnbeaten, analytics.StreakTypeCoachUnbeaten:
		titleText = fmt.Sprintf("%d МАТЧЕЙ БЕЗ ПОРАЖЕНИЙ", rec.Length)
	case analytics.StreakTypeTeamNoWin:
		titleText = fmt.Sprintf("%d МАТЧЕЙ БЕЗ ПОБЕД", rec.Length)
	case analytics.StreakTypeTeamScoring:
		titleText = fmt.Sprintf("%d МАТЧЕЙ С ЗАБИТЫМИ ГОЛАМИ", rec.Length)
	case analytics.StreakTypeTeamCleanSheet:
		titleText = fmt.Sprintf("%d СУХИХ МАТЧЕЙ ПОДРЯД", rec.Length)
	default:
		titleText = fmt.Sprintf("СЕРИЯ: %d МАТЧЕЙ", rec.Length)
	}

	heading := strings.TrimSpace(fmt.Sprintf("%s %s %s: %s", flag, icon, strings.ToUpper(rec.EntityName), titleText))
	blocks = append(blocks, RichBlock{
		Type: "heading",
		Size: 3,
		Text: heading,
	})

	scopeName := rec.ScopeName
	if scopeName == "" {
		scopeName = "В чемпионате"
	}
	subHeading := fmt.Sprintf("🏆 %s · %s", strings.ToUpper(rec.LeagueName), strings.ToUpper(scopeName))
	if rec.LeagueName == "" {
		subHeading = fmt.Sprintf("🏆 %s", strings.ToUpper(scopeName))
	}
	blocks = append(blocks, RichBlock{
		Type: "heading",
		Size: 4,
		Text: subHeading,
	})

	// Таблица 1: Хронология последних матчей серии (до 7 матчей)
	if len(rec.FixturesHistory) > 0 {
		history := rec.FixturesHistory
		startIdx := 0
		if len(history) > 7 {
			startIdx = len(history) - 7
		}

		var matchCells [][]RichBlockTableCell
		matchCells = append(matchCells, []RichBlockTableCell{
			{Text: "Дата", IsHeader: true, Align: "center"},
			{Text: "Соперник", IsHeader: true, Align: "left"},
			{Text: "Счёт", IsHeader: true, Align: "center"},
			{Text: "Итог", IsHeader: true, Align: "center"},
		})

		for i := startIdx; i < len(history); i++ {
			h := history[i]
			venue := "Д"
			if !h.IsHome {
				venue = "Г"
			}
			resEmoji := "🟢"
			if h.Result == "D" {
				resEmoji = "🟡"
			} else if h.Result == "L" {
				resEmoji = "🔴"
			}

			matchCells = append(matchCells, []RichBlockTableCell{
				{Text: h.DateStr, Align: "center"},
				{Text: fmt.Sprintf("%s (%s)", h.OpponentName, venue), Align: "left"},
				{Text: fmt.Sprintf("%d:%d", h.TeamGoals, h.OpponentGoals), Align: "center", IsHeader: true},
				{Text: resEmoji, Align: "center"},
			})
		}

		blocks = append(blocks, RichBlock{
			Type:       "table",
			IsBordered: true,
			IsStriped:  true,
			IsCompact:  true,
			Cells:      matchCells,
		})
	}

	// Таблица 2: Сводная статистика серии
	scored := 0
	conceded := 0
	cleanSheets := 0
	if val, ok := rec.Metrics["goals_scored"].(float64); ok {
		scored = int(val)
	} else if val, ok := rec.Metrics["goals_scored"].(int); ok {
		scored = val
	}
	if val, ok := rec.Metrics["goals_conceded"].(float64); ok {
		conceded = int(val)
	} else if val, ok := rec.Metrics["goals_conceded"].(int); ok {
		conceded = val
	}
	if val, ok := rec.Metrics["clean_sheets"].(float64); ok {
		cleanSheets = int(val)
	} else if val, ok := rec.Metrics["clean_sheets"].(int); ok {
		cleanSheets = val
	}

	avgScored := 0.0
	avgConceded := 0.0
	if rec.Length > 0 {
		avgScored = float64(scored) / float64(rec.Length)
		avgConceded = float64(conceded) / float64(rec.Length)
	}

	var statsCells [][]RichBlockTableCell
	if analytics.IsNegativeStreakType(rec.StreakType) {
		if rec.IsRecordLeague {
			statsCells = append(statsCells, []RichBlockTableCell{
				{Text: "Статус в лиге", Align: "left", IsHeader: true},
				{Text: "⚠️ АНТИРЕКОРД СЕЗОНА", Align: "center", IsHeader: true},
			})
		} else if rec.IsRecordClub {
			statsCells = append(statsCells, []RichBlockTableCell{
				{Text: "Статус в клубе", Align: "left", IsHeader: true},
				{Text: "📉 ХУДШАЯ СЕРИЯ СЕЗОНА", Align: "center", IsHeader: true},
			})
		}
	} else {
		if rec.IsRecordLeague {
			statsCells = append(statsCells, []RichBlockTableCell{
				{Text: "Статус в лиге", Align: "left", IsHeader: true},
				{Text: "🔥 ЛУЧШАЯ СЕРИЯ СЕЗОНА", Align: "center", IsHeader: true},
			})
		} else if rec.IsRecordClub {
			statsCells = append(statsCells, []RichBlockTableCell{
				{Text: "Статус в клубе", Align: "left", IsHeader: true},
				{Text: "⭐ ЛУЧШАЯ СЕРИЯ КЛУБА", Align: "center", IsHeader: true},
			})
		}
	}

	if rec.CoachName != "" {
		statsCells = append(statsCells, []RichBlockTableCell{
			{Text: "Главный тренер", Align: "left"},
			{Text: rec.CoachName, Align: "center"},
		})
	}
	statsCells = append(statsCells, []RichBlockTableCell{
		{Text: "Забито голов", Align: "left"},
		{Text: fmt.Sprintf("%d (в ср. %.1f)", scored, avgScored), Align: "center"},
	})
	statsCells = append(statsCells, []RichBlockTableCell{
		{Text: "Пропущено", Align: "left"},
		{Text: fmt.Sprintf("%d (в ср. %.1f)", conceded, avgConceded), Align: "center"},
	})
	statsCells = append(statsCells, []RichBlockTableCell{
		{Text: "«Сухих» матчей", Align: "left"},
		{Text: fmt.Sprintf("%d из %d", cleanSheets, rec.Length), Align: "center"},
	})
	if rec.StreakType == analytics.StreakTypeTeamWin || rec.StreakType == analytics.StreakTypeCoachWin {
		maxPts := rec.Length * 3
		statsCells = append(statsCells, []RichBlockTableCell{
			{Text: "Набрано очков", Align: "left", IsHeader: true},
			{Text: fmt.Sprintf("%d из %d (100%%)", maxPts, maxPts), Align: "center", IsHeader: true},
		})
	}

	blocks = append(blocks, RichBlock{
		Type:       "table",
		IsBordered: true,
		IsStriped:  true,
		IsCompact:  true,
		Cells:      statsCells,
	})

	return RichMessagePayload{Blocks: blocks}
}

func buildFactShortPosterCaption(rec analytics.StreakRecord) string {
	_, flag := analytics.GetLeagueNameAndFlag(rec.LeagueID)
	icon := rec.StreakTypeIcon
	if icon == "" {
		icon = "🔥"
	}
	var titleText string
	switch rec.StreakType {
	case analytics.StreakTypeTeamWin, analytics.StreakTypeCoachWin:
		titleText = fmt.Sprintf("%d ПОБЕД ПОДРЯД", rec.Length)
	case analytics.StreakTypeTeamUnbeaten, analytics.StreakTypeCoachUnbeaten:
		titleText = fmt.Sprintf("%d МАТЧЕЙ БЕЗ ПОРАЖЕНИЙ", rec.Length)
	case analytics.StreakTypeTeamNoWin:
		titleText = fmt.Sprintf("%d МАТЧЕЙ БЕЗ ПОБЕД", rec.Length)
	case analytics.StreakTypeTeamScoring:
		titleText = fmt.Sprintf("%d МАТЧЕЙ С ЗАБИТЫМИ ГОЛАМИ", rec.Length)
	case analytics.StreakTypeTeamCleanSheet:
		titleText = fmt.Sprintf("%d СУХИХ МАТЧЕЙ ПОДРЯД", rec.Length)
	default:
		titleText = fmt.Sprintf("СЕРИЯ: %d МАТЧЕЙ", rec.Length)
	}
	return fmt.Sprintf("%s %s <b>%s: %s</b>\n⬇️ <i>Хронология матчей и статистика серии — в таблице ниже.</i>",
		flag, icon, strings.ToUpper(rec.EntityName), titleText)
}

// dispatchFacts всегда актуализирует расчёт серий по всем активным лигам (active = true),
// выбирает лучшую неопубликованную живую серию и публикует постер 1200x1200px + нативную таблицу (единый стиль канала).
func dispatchFacts(ctx context.Context, taskData config.TaskData, log *zap.Logger) error {
	pool := db.DBx.PGxPool
	if pool == nil {
		return fmt.Errorf("database pool is not initialized")
	}

	// Не хардкодим LeagueID = 8: при LeagueID == 0 аналитика автоматически охватывает ВСЕ активные лиги (pl.active = true)!
	filter := buildStreaksFilterFromTaskData(taskData)

	// 1. Всегда пересчитываем активные серии перед выбором карточки, чтобы исключить устаревший кэш после мидвиков/пятниц
	log.Info("recalculating fresh streaks before fact selection",
		zap.Int("league_id", filter.LeagueID),
		zap.Int64("team_id", filter.TeamID),
	)
	if _, cErr := analytics.ComputeAndSaveTeamStreaks(ctx, pool, filter); cErr != nil {
		return fmt.Errorf("ComputeAndSaveTeamStreaks in dispatchFacts: %w", cErr)
	}

	// 2. Загружаем пул активных серий по всем подходящим лигам
	streaks, err := analytics.GetTopActiveStreaks(ctx, pool, filter, 80)
	if err != nil {
		return fmt.Errorf("GetTopActiveStreaks: %w", err)
	}

	if len(streaks) == 0 {
		fmt.Printf("ℹ️ Активных серий для выбранных параметров (лига: %d, команда: %d) не найдено.\n",
			filter.LeagueID, filter.TeamID)
		return nil
	}

	var channelID int64
	if config.Config.TG != nil {
		channelID, _ = strconv.ParseInt(config.Config.TG.ChannelID, 10, 64)
	}

	var history []PublishedFactHistoryItem
	if !taskData.GetForce() {
		history = loadRecentPublishedFactsHistory(ctx, pool, channelID)
	}

	requireThreshold := (filter.TeamID == 0 && !taskData.GetForce())
	selected, ok := SelectBestStreakCandidate(streaks, history, requireThreshold)
	if !ok || selected == nil {
		fmt.Println("ℹ️ На сегодня нет новых значимых серий для публикации (все актуальные топ-серии уже выходили и ждут новых матчей).")
		return nil
	}

	topStreak := *selected
	log.Info("selected top streak for publication",
		zap.Int64("streak_id", topStreak.ID),
		zap.Int("league_id", topStreak.LeagueID),
		zap.String("entity", topStreak.EntityName),
		zap.String("type", topStreak.StreakType),
		zap.Int("length", topStreak.Length),
		zap.Float64("score", topStreak.InterestScore),
	)

	// 2. Рендеринг инфографики 1200x1200px в PNG
	vm := viewmodel.BuildFactCardViewModel(topStreak)
	templatePath := filepath.Join("template", "fact_card_template.html")

	outputPath := taskData.GetOutput()
	if outputPath == "" {
		outputPath = fmt.Sprintf("facts_%d_%d.png", topStreak.LeagueID, topStreak.EntityID)
	}

	log.Info("rendering fact card PNG", zap.String("output", outputPath))
	if err := renderer.RenderFactCardPNG(vm, templatePath, outputPath); err != nil {
		return fmt.Errorf("RenderFactCardPNG: %w", err)
	}
	log.Info("fact card PNG rendered successfully", zap.String("file", outputPath))

	// 3. Формирование текста поста Telegram
	botUser := "football_data_lab_bot"
	shortName := "data_lab"
	baseURL := "https://t.me/football_data_lab_bot/data_lab"
	if config.Config.WebApp != nil {
		if config.Config.WebApp.BotUsername != "" {
			botUser = config.Config.WebApp.BotUsername
		}
		if config.Config.WebApp.BotShortName != "" {
			shortName = config.Config.WebApp.BotShortName
		}
		if config.Config.WebApp.BaseURL != "" {
			baseURL = config.Config.WebApp.BaseURL
		}
	}

	postCfg := copywriter.FactPostConfig{
		LeagueName:   topStreak.LeagueName,
		LeagueID:     topStreak.LeagueID,
		BotUsername:  botUser,
		BotShortName: shortName,
		BaseURL:      baseURL,
	}

	streakURL := fmt.Sprintf("https://t.me/%s/%s?startapp=%d_matches", botUser, shortName, topStreak.LeagueID)
	tableURL := fmt.Sprintf("https://t.me/%s/%s?startapp=%d_table", botUser, shortName, topStreak.LeagueID)

	postText := copywriter.GenerateFactHTMLPost(topStreak, postCfg)
	postText = fmt.Sprintf("%s\n\n<a href=\"%s\">Все серии</a> · <a href=\"%s\">Турнирная таблица</a>", postText, streakURL, tableURL)
	richPayload := BuildFactRichPayload(topStreak)
	shortCaption := buildFactShortPosterCaption(topStreak)
	style := strings.ToLower(strings.TrimSpace(taskData.GetStyle()))

	// 4. Dry-run режим
	if !taskData.GetPublish() {
		fmt.Printf("\n=== [Dry Run] Факты & серии (%s, стиль: %s, Нативная таблица: %d блоков) ===\n\n%s\n\n",
			topStreak.EntityName, style, len(richPayload.Blocks), postText)
		fmt.Printf("🖼 Инфографика сохранена: %s (1200x1200px)\n", outputPath)
		return nil
	}

	// 5. Публикация в Telegram
	tg := config.Config.TG
	if tg == nil || tg.BotToken == "" || tg.ChannelID == "" {
		return fmt.Errorf("telegram configuration missing (BotToken or ChannelID is empty)")
	}

	channelID, _ = strconv.ParseInt(tg.ChannelID, 10, 64)
	storage := getStorage(ctx)

	seasonID := 0
	if topStreak.EndSeasonID != nil {
		seasonID = *topStreak.EndSeasonID
	}

	var keyboard *InlineKeyboardMarkup = nil

	pubCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	log.Info("publishing fact card to telegram",
		zap.String("channel", tg.ChannelID),
		zap.String("entity", topStreak.EntityName),
		zap.Int("length", topStreak.Length),
		zap.String("style", style),
	)

	var msgID int64
	switch style {
	case "card":
		// Классический режим: 1 сообщение (PNG + длинная HTML-подпись)
		id, err := SendPhotoWithKeyboard(pubCtx, tg.BotToken, tg.ChannelID, postText, outputPath, keyboard)
		if err != nil {
			return fmt.Errorf("SendPhotoWithKeyboard: %w", err)
		}
		msgID = id
	case "table":
		// Чисто табличный режим без PNG-постера
		id, err := SendRichMessage(pubCtx, tg.BotToken, tg.ChannelID, richPayload, keyboard)
		if err != nil {
			return fmt.Errorf("SendRichMessage facts: %w", err)
		}
		msgID = id
	default:
		// Единый боевой стиль канала (как roundResults): постер 1200x1200 с лаконичной подписью + нативная таблица следом
		photoID, err := SendPhotoWithKeyboard(pubCtx, tg.BotToken, tg.ChannelID, shortCaption, outputPath, keyboard)
		if err != nil {
			return fmt.Errorf("SendPhotoWithKeyboard (fact poster): %w", err)
		}
		msgID = photoID

		tableID, rErr := SendRichMessage(pubCtx, tg.BotToken, tg.ChannelID, richPayload, keyboard)
		if rErr != nil {
			log.Warn("SendRichMessage failed for facts table, falling back to HTML text", zap.Error(rErr))
			_, _ = SendTextMessageWithKeyboardAndPreview(pubCtx, tg.BotToken, tg.ChannelID, postText, keyboard, &LinkPreviewOptions{IsDisabled: true})
		} else {
			fmt.Printf("✅ Нативная таблица серии опубликована следом (Message ID: %d)!\n", tableID)
		}
	}

	log.Info("fact card published successfully",
		zap.String("channel", tg.ChannelID),
		zap.Int64("message_id", msgID),
	)
	fmt.Printf("✅ Карточка факта и серии опубликована в Telegram (%s)! Message ID: %d\n", tg.ChannelID, msgID)

	// Сохранение в БД с фиксацией EndFixtureID и метаданных серии (для точной дедупликации и отслеживания продолжений 6 -> 7)
	if storage != nil {
		var endFixInt *int
		var endFixInt64 int64
		if topStreak.EndFixtureID != nil && *topStreak.EndFixtureID > 0 {
			endFixInt64 = *topStreak.EndFixtureID
			f := int(endFixInt64)
			endFixInt = &f
		}
		metaBytes, _ := json.Marshal(map[string]interface{}{
			"entity_id":      topStreak.EntityID,
			"entity_name":    topStreak.EntityName,
			"streak_type":    topStreak.StreakType,
			"scope":          topStreak.Scope,
			"length":         topStreak.Length,
			"end_fixture_id": endFixInt64,
		})
		pub := &Publication{
			ChannelID:       channelID,
			MessageID:       &msgID,
			PublicationType: PubTypeFacts,
			LeagueID:        &topStreak.LeagueID,
			SeasonID:        &seasonID,
			RoundID:         topStreak.EndRoundID,
			FixtureID:       endFixInt,
			Title:           fmt.Sprintf("%s — Серия %d матчей (%s)", topStreak.EntityName, topStreak.Length, topStreak.StreakTypeName),
			TextContent:     postText,
			MediaURL:        outputPath,
			MediaType:       MediaTypePhoto,
			Metadata:        metaBytes,
			Status:          StatusPublished,
		}
		if _, saveErr := storage.Create(ctx, pub); saveErr != nil {
			log.Warn("failed to record publication to database", zap.Error(saveErr))
		}
	}

	return nil
}

// dispatchRefreshFacts перерисовывает PNG-карточку и обновляет текст (через editMessageMedia)
// для карточек facts, вышедших за последние 24 часа (например при актуализации бейджей антирекордов).
func dispatchRefreshFacts(ctx context.Context, taskData config.TaskData, log *zap.Logger) error {
	pool := db.DBx.PGxPool
	if pool == nil {
		return fmt.Errorf("database pool is not initialized")
	}

	rows, err := pool.Query(ctx, `
		SELECT id, message_id, COALESCE(league_id, 0), COALESCE(metadata, '{}'::jsonb)
		FROM telegram_publications
		WHERE publication_type = 'facts'
		  AND status = 'published'
		  AND message_id IS NOT NULL
		  AND created_at >= NOW() - INTERVAL '24 hours'
		ORDER BY id ASC
	`)
	if err != nil {
		return fmt.Errorf("query recent facts publications: %w", err)
	}
	defer rows.Close()

	type factPubTarget struct {
		pubID      int64
		messageID  int64
		leagueID   int
		entityID   int64
		streakType string
		scope      string
	}
	var targets []factPubTarget
	for rows.Next() {
		var t factPubTarget
		var metaRaw []byte
		if err := rows.Scan(&t.pubID, &t.messageID, &t.leagueID, &metaRaw); err != nil {
			continue
		}
		var meta struct {
			EntityID   int64  `json:"entity_id"`
			StreakType string `json:"streak_type"`
			Scope      string `json:"scope"`
		}
		_ = json.Unmarshal(metaRaw, &meta)
		t.entityID = meta.EntityID
		t.streakType = meta.StreakType
		t.scope = meta.Scope
		if t.entityID > 0 {
			targets = append(targets, t)
		}
	}

	if len(targets) == 0 {
		fmt.Println("ℹ️ За последние 24 часа опубликованных карточек facts не найдено.")
		return nil
	}

	tg := config.Config.TG
	if taskData.GetPublish() && (tg == nil || tg.BotToken == "" || tg.ChannelID == "") {
		return fmt.Errorf("telegram configuration missing")
	}

	botUser := "football_data_lab_bot"
	shortName := "data_lab"
	baseURL := "https://t.me/football_data_lab_bot/data_lab"
	if config.Config.WebApp != nil {
		if config.Config.WebApp.BotUsername != "" {
			botUser = config.Config.WebApp.BotUsername
		}
		if config.Config.WebApp.BotShortName != "" {
			shortName = config.Config.WebApp.BotShortName
		}
		if config.Config.WebApp.BaseURL != "" {
			baseURL = config.Config.WebApp.BaseURL
		}
	}

	for _, t := range targets {
		filter := analytics.StreaksFilter{
			LeagueID:   t.leagueID,
			StreakType: t.streakType,
			Scope:      t.scope,
			Locale:     "ru",
		}
		_, _ = analytics.ComputeAndSaveTeamStreaks(ctx, pool, filter)
		streaks, sErr := analytics.GetTopActiveStreaks(ctx, pool, filter, 50)
		if sErr != nil {
			continue
		}

		var matched *analytics.StreakRecord
		for i := range streaks {
			if streaks[i].EntityID == t.entityID {
				matched = &streaks[i]
				break
			}
		}
		if matched == nil {
			continue
		}

		vm := viewmodel.BuildFactCardViewModel(*matched)
		templatePath := filepath.Join("template", "fact_card_template.html")
		outputPath := fmt.Sprintf("facts_refresh_%d_%d.png", matched.LeagueID, matched.EntityID)
		if err := renderer.RenderFactCardPNG(vm, templatePath, outputPath); err != nil {
			return fmt.Errorf("RenderFactCardPNG: %w", err)
		}
		defer os.Remove(outputPath)

		postCfg := copywriter.FactPostConfig{
			LeagueName:   matched.LeagueName,
			LeagueID:     matched.LeagueID,
			BotUsername:  botUser,
			BotShortName: shortName,
			BaseURL:      baseURL,
		}
		streakURL := fmt.Sprintf("https://t.me/%s/%s?startapp=%d_matches", botUser, shortName, matched.LeagueID)
		tableURL := fmt.Sprintf("https://t.me/%s/%s?startapp=%d_table", botUser, shortName, matched.LeagueID)
		postText := fmt.Sprintf("%s\n\n<a href=\"%s\">Все серии</a> · <a href=\"%s\">Турнирная таблица</a>",
			copywriter.GenerateFactHTMLPost(*matched, postCfg), streakURL, tableURL)

		fmt.Printf("\n=== ОБНОВЛЕНИЕ КАРТОЧКИ FACTS #%d (Message ID: %d, Бейдж: %s) ===\n%s\n",
			t.pubID, t.messageID, vm.RecordBadge, postText)

		if !taskData.GetPublish() {
			continue
		}

		if err := EditMessagePhoto(ctx, tg.BotToken, tg.ChannelID, t.messageID, postText, outputPath, nil); err != nil {
			return fmt.Errorf("editMessageMedia for message %d: %w", t.messageID, err)
		}
		_, _ = pool.Exec(ctx, "UPDATE telegram_publications SET text_content = $1, updated_at = NOW() WHERE id = $2", postText, t.pubID)
		fmt.Printf("✅ Карточка и подпись Message ID %d успешно обновлены в Telegram!\n", t.messageID)
	}

	return nil
}

func buildStreaksFilterFromTaskData(taskData config.TaskData) analytics.StreaksFilter {
	filter := analytics.StreaksFilter{
		LeagueID: taskData.GetLeagueId(),
		Locale:   taskData.GetLocale(),
	}

	if filter.Locale == "" {
		filter.Locale = "ru"
	}

	if tIDStr := taskData.GetTeamId(); tIDStr != "" {
		if tID, err := strconv.ParseInt(tIDStr, 10, 64); err == nil {
			filter.TeamID = tID
		}
	}

	if cIDStr := taskData.GetCoachesId(); cIDStr != "" {
		if cID, err := strconv.Atoi(cIDStr); err == nil {
			filter.CoachID = cID
		}
	}

	if pIDStr := taskData.GetPlayerId(); pIDStr != "" {
		if pID, err := strconv.ParseInt(pIDStr, 10, 64); err == nil {
			filter.PlayerID = pID
		}
	}

	if sIDStr := taskData.GetSeasonsId(); sIDStr != "" {
		if sID, err := strconv.Atoi(sIDStr); err == nil {
			filter.SeasonID = sID
		}
	}

	if child := taskData.GetTaskChild(); child != "" {
		switch strings.ToLower(child) {
		case "win", "team_win":
			filter.StreakType = analytics.StreakTypeTeamWin
		case "unbeaten", "team_unbeaten":
			filter.StreakType = analytics.StreakTypeTeamUnbeaten
		case "scoring", "team_scoring":
			filter.StreakType = analytics.StreakTypeTeamScoring
		case "cleansheet", "clean_sheet", "team_clean_sheet":
			filter.StreakType = analytics.StreakTypeTeamCleanSheet
		case "nowin", "no_win", "team_no_win":
			filter.StreakType = analytics.StreakTypeTeamNoWin
		case "home":
			filter.Scope = analytics.StreakScopeHome
		case "away":
			filter.Scope = analytics.StreakScopeAway
		}
	}

	return filter
}

