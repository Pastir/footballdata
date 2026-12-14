package scheduler

import (
	"context"
	"fmt"
	"time"

	"github.com/Pastir/footballdata/analytics"
	"github.com/Pastir/footballdata/config"
	"github.com/Pastir/footballdata/publisher"
	"github.com/jackc/pgx/v4/pgxpool"
)

// DBTaskProvider предоставляет созревшие задачи на публикацию на основе анализа реальных данных БД:
// 1. Вторничные / послематчевые итоги тура (roundResults / tuesdaySummary) по готовности закрытия туров.
// 2. Пятничные превью уикенда (weekendHub) перед первыми матчами пятницы.
type DBTaskProvider struct {
	pool      *pgxpool.Pool
	storage   publisher.Storage
	botToken  string
	channelID int64
	leagues   []int
}

// NewDBTaskProvider создаёт провайдер задач планировщика.
func NewDBTaskProvider(
	pool *pgxpool.Pool,
	storage publisher.Storage,
	botToken string,
	channelID int64,
	leagues []int,
) *DBTaskProvider {
	if len(leagues) == 0 {
		// По умолчанию 5 ведущих европейских чемпионатов:
		// 8 — АПЛ, 564 — Ла Лига, 384 — Серия А, 82 — Бундеслига, 301 — Лига 1
		leagues = []int{8, 564, 384, 82, 301}
	}
	return &DBTaskProvider{
		pool:      pool,
		storage:   storage,
		botToken:  botToken,
		channelID: channelID,
		leagues:   leagues,
	}
}

// CheckRoundStatusAll возвращает диагностическую информацию по статусу закрытия туров для всех отслеживаемых лиг.
func (p *DBTaskProvider) CheckRoundStatusAll(ctx context.Context, now time.Time) ([]analytics.RoundClosingStatus, error) {
	if p.pool == nil {
		return nil, fmt.Errorf("database pool is nil")
	}

	var results []analytics.RoundClosingStatus
	for _, leagueID := range p.leagues {
		status, err := analytics.GetRoundClosingStatus(ctx, p.pool, leagueID, now)
		if err != nil {
			// Пропускаем лигу или фиксируем ошибку
			continue
		}
		results = append(results, *status)
	}
	return results, nil
}

// GetDueTasks возвращает список публикаций, готовых к отправке в канал на текущий момент времени.
func (p *DBTaskProvider) GetDueTasks(ctx context.Context, now time.Time) ([]PublicationTask, error) {
	var tasks []PublicationTask

	// 1. Проверяем итоги туров (roundResults) по каждой лиге
	for _, leagueID := range p.leagues {
		status, err := analytics.GetRoundClosingStatus(ctx, p.pool, leagueID, now)
		if err != nil {
			continue
		}

		if !status.IsReadyForClosing {
			continue
		}

		st := *status

		// 1.1 Проверяем результаты тура (roundResults)
		if p.storage != nil {
			already, err := p.storage.IsAlreadyPublished(ctx, p.channelID, publisher.PubTypeRoundResults, status.LeagueID, status.RoundID)
			if err == nil && !already {
				// Stale check
				if !status.EndingAt.IsZero() && now.Sub(status.EndingAt) > 36*time.Hour {
					_ = p.storage.RecordSkipped(ctx, p.channelID, publisher.PubTypeRoundResults, status.LeagueID, status.RoundID,
						fmt.Sprintf("stale round results: ended at %s (>36h ago)", status.EndingAt.Format("2006-01-02 15:04")))
				} else {
					tasks = append(tasks, PublicationTask{
						ChannelID:       p.channelID,
						BotToken:        p.botToken,
						PublicationType: publisher.PubTypeRoundResults,
						LeagueID:        st.LeagueID,
						SeasonID:        st.SeasonID,
						RoundID:         st.RoundID,
						Title:           fmt.Sprintf("%s — %s Результаты тура", st.LeagueName, st.RoundName),
						ExecuteFunc: func(execCtx context.Context) error {
							var td config.TaskData
							td.Init()
							td.Args = config.LineArgs{
								TaskName: "PublishToTelegram",
								Type:     "roundResults",
								LeagueId: st.LeagueID,
								RoundId:  st.RoundID,
								Publish:  true,
							}
							return publisher.Dispatch(execCtx, td)
						},
					})
				}
			}
		}

		// 1.2 Автопилот: Карточка аномалии и драмы тура (banter)
		if p.storage != nil {
			alreadyBanter, err := p.storage.IsAlreadyPublished(ctx, p.channelID, publisher.PubTypeBanter, status.LeagueID, status.RoundID)
			if err == nil && !alreadyBanter {
				if status.EndingAt.IsZero() || now.Sub(status.EndingAt) <= 36*time.Hour {
					anomalies, err := analytics.FindRoundAnomalies(ctx, p.pool, status.LeagueID, status.RoundID)
					if err == nil && len(anomalies) > 0 && anomalies[0].SeverityScore >= 75.0 {
						best := anomalies[0]
						tasks = append(tasks, PublicationTask{
							ChannelID:       p.channelID,
							BotToken:        p.botToken,
							PublicationType: publisher.PubTypeBanter,
							LeagueID:        st.LeagueID,
							SeasonID:        st.SeasonID,
							RoundID:         st.RoundID,
							Title:           fmt.Sprintf("%s — %s Карточка драмы (%s, Score: %.1f)", st.LeagueName, st.RoundName, best.BadgeText, best.SeverityScore),
							ExecuteFunc: func(execCtx context.Context) error {
								var td config.TaskData
								td.Init()
								td.Args = config.LineArgs{
									TaskName: "PublishToTelegram",
									Type:     "banter",
									LeagueId: st.LeagueID,
									RoundId:  st.RoundID,
									Publish:  true,
								}
								return publisher.Dispatch(execCtx, td)
							},
						})
					}
				}
			}
		}
	}

	// 2. Универсальная проверка анонсов полноценных туров (без привязки к пятнице и без зависимости от АПЛ)
	// Анонсы разрешены начиная с 09:00 UTC, чтобы не пересекаться с утренними итогами туров в 05:00 UTC.
	nowUTC := now.UTC()
	var clusterRoundCands []analytics.UpcomingRoundCandidate
	anyFullRoundDueNow := false

	if nowUTC.Hour() >= 9 {
		for _, leagueID := range p.leagues {
			cand, err := analytics.GetUpcomingFullRoundCandidate(ctx, p.pool, leagueID, nowUTC)
			if err != nil || cand == nil {
				continue
			}

			if p.storage != nil {
				already, aErr := p.storage.IsAlreadyPublished(ctx, p.channelID, publisher.PubTypeRoundFixtures, cand.LeagueID, cand.RoundID)
				if aErr == nil && already {
					continue
				}
			}

			timeToMatch := cand.FirstKickoff.Sub(nowUTC)
			if timeToMatch <= 0 || timeToMatch > 60*time.Hour {
				continue
			}

			clusterRoundCands = append(clusterRoundCands, *cand)

			// Проверяем, наступил ли момент выпуска анонса для этой лиги (<= 36 часов до первого свистка)
			if timeToMatch <= 36*time.Hour {
				// Защита при турах «внахлёст»: если предыдущий тур этой же лиги закончился вчера вечером
				// (и его итоги выходили сегодня утром в 05:00 UTC), а новый тур стартует только завтра (> 14ч),
				// ждём вечернего слота 17:00 UTC!
				waitEveningSlot := false
				if timeToMatch > 14*time.Hour && cand.PrevRoundLastKickoff != nil {
					sincePrev := nowUTC.Sub(*cand.PrevRoundLastKickoff)
					if sincePrev >= 0 && sincePrev < 24*time.Hour && nowUTC.Hour() < 17 {
						waitEveningSlot = true
					}
				}
				if !waitEveningSlot {
					anyFullRoundDueNow = true
				}
			}
		}

		if anyFullRoundDueNow && len(clusterRoundCands) > 0 {
			if len(clusterRoundCands) >= 2 {
				// Играют 2 и более лиг в текущем окне — выпускаем сводный пакет (Альбом + Нативная таблица)
				first := clusterRoundCands[0]
				tasks = append(tasks, PublicationTask{
					ChannelID:       p.channelID,
					BotToken:        p.botToken,
					PublicationType: publisher.PubTypeRoundFixtures,
					LeagueID:        first.LeagueID,
					SeasonID:        first.SeasonID,
					RoundID:         first.RoundID,
					Title:           fmt.Sprintf("Пакет расписания туров (%d лиг)", len(clusterRoundCands)),
					ExecuteFunc: func(execCtx context.Context) error {
						var td config.TaskData
						td.Init()
						td.Args = config.LineArgs{
							TaskName: "PublishToTelegram",
							Type:     "weekendHub",
							Publish:  true,
						}
						return publisher.Dispatch(execCtx, td)
					},
				})
			} else {
				// Играет ровно 1 лига (например, сольный мидвик-тур АПЛ) — выпускаем сольный анонс тура этой лиги
				solo := clusterRoundCands[0]
				tasks = append(tasks, PublicationTask{
					ChannelID:       p.channelID,
					BotToken:        p.botToken,
					PublicationType: publisher.PubTypeRoundFixtures,
					LeagueID:        solo.LeagueID,
					SeasonID:        solo.SeasonID,
					RoundID:         solo.RoundID,
					Title:           fmt.Sprintf("%s — Тур %s: Анонс расписания", solo.LeagueName, solo.RoundName),
					ExecuteFunc: func(execCtx context.Context) error {
						var td config.TaskData
						td.Init()
						td.Args = config.LineArgs{
							TaskName: "PublishToTelegram",
							Type:     "roundFixtures",
							LeagueId: solo.LeagueID,
							RoundId:  solo.RoundID,
							Publish:  true,
						}
						return publisher.Dispatch(execCtx, td)
					},
				})
			}
		}

		// 3. Проверка одиночных вынесенных / перенесённых матчей дня (например, 2 матча 23-го тура Ла Лиги посреди недели)
		resched, rErr := analytics.GetUpcomingRescheduledFixtures(ctx, p.pool, p.leagues, nowUTC, "ru")
		if rErr == nil && len(resched) > 0 {
			var filteredResched []analytics.RescheduledFixtureItem
			for _, it := range resched {
				if p.storage != nil {
					if already, aErr := p.storage.IsAlreadyPublished(ctx, p.channelID, publisher.PubTypeRoundFixtures, it.LeagueID, it.RoundID); aErr == nil && already {
						continue
					}
				}
				filteredResched = append(filteredResched, it)
			}

			if len(filteredResched) > 0 {
				dateKey := 0
				_, _ = fmt.Sscanf(filteredResched[0].FixtureStart.UTC().Format("20060102"), "%d", &dateKey)
				alreadyDay := false
				if p.storage != nil && dateKey > 0 {
					alreadyDay, _ = p.storage.IsAlreadyPublished(ctx, p.channelID, publisher.PubTypeRescheduledFixtures, 0, dateKey)
				}
				if !alreadyDay && dateKey > 0 {
					tasks = append(tasks, PublicationTask{
						ChannelID:       p.channelID,
						BotToken:        p.botToken,
						PublicationType: publisher.PubTypeRescheduledFixtures,
						LeagueID:        0,
						RoundID:         dateKey,
						Title:           fmt.Sprintf("Анонс вынесенных/перенесённых матчей дня (%d матчей)", len(filteredResched)),
						ExecuteFunc: func(execCtx context.Context) error {
							var td config.TaskData
							td.Init()
							td.Args = config.LineArgs{
								TaskName: "PublishToTelegram",
								Type:     "rescheduledFixtures",
								Publish:  true,
							}
							return publisher.Dispatch(execCtx, td)
						},
					})
				}
			}
		}

		// 4. Календарный автопилот купонов (без привязки к дням недели — работает на выходных, мидвиках, праздниках и еврокубках)
		// 4.1 Кластерные купоны: Экспресс 1X2 (3–5 матчей) и Смарт-Экспресс (микс рынков),
		// когда в ближайшие 72ч запланировано >= 8 матчей с котировками и до первого матча осталось <= 24ч.
		clusterMatches, cErr := analytics.FetchUpcomingWindowCandidateMatches(ctx, p.pool, p.leagues, nowUTC.Add(30*time.Minute), nowUTC.Add(72*time.Hour))
		if cErr == nil && len(clusterMatches) >= 8 {
			timeToFirst := clusterMatches[0].StartingAt.Sub(nowUTC)
			if timeToFirst <= 24*time.Hour && timeToFirst >= 30*time.Minute {
				year, week := nowUTC.ISOWeek()
				slot := 2
				if nowUTC.Weekday() >= time.Monday && nowUTC.Weekday() <= time.Thursday {
					slot = 1
				}
				clusterKey := year*1000 + week*10 + slot

				// 4.1.a Экспресс 1X2 (3–5 матчей, 8-факторная модель)
				already1X2 := false
				if p.storage != nil {
					already1X2, _ = p.storage.IsAlreadyPublished(ctx, p.channelID, publisher.PubTypeExpress1X2, 0, clusterKey)
				}
				if !already1X2 {
					tasks = append(tasks, PublicationTask{
						ChannelID:       p.channelID,
						BotToken:        p.botToken,
						PublicationType: publisher.PubTypeExpress1X2,
						LeagueID:        0,
						RoundID:         clusterKey,
						Title:           fmt.Sprintf("Экспресс 1X2 (кластер %d, %d матчей)", clusterKey, len(clusterMatches)),
						ExecuteFunc: func(execCtx context.Context) error {
							var td config.TaskData
							td.Init()
							td.Args = config.LineArgs{
								TaskName: "PublishToTelegram",
								Type:     "express1x2",
								RoundId:  clusterKey,
								Publish:  true,
							}
							return publisher.Dispatch(execCtx, td)
						},
					})
				}

				// 4.1.b Смарт-Экспресс (микс рынков на реальной статистике)
				alreadySmart := false
				if p.storage != nil {
					alreadySmart, _ = p.storage.IsAlreadyPublished(ctx, p.channelID, publisher.PubTypeExpress, 0, clusterKey)
				}
				if !alreadySmart {
					tasks = append(tasks, PublicationTask{
						ChannelID:       p.channelID,
						BotToken:        p.botToken,
						PublicationType: publisher.PubTypeExpress,
						LeagueID:        0,
						RoundID:         clusterKey,
						Title:           fmt.Sprintf("Смарт-Экспресс (кластер %d, %d матчей)", clusterKey, len(clusterMatches)),
						ExecuteFunc: func(execCtx context.Context) error {
							var td config.TaskData
							td.Init()
							td.Args = config.LineArgs{
								TaskName: "PublishToTelegram",
								Type:     "express",
								RoundId:  clusterKey,
								Publish:  true,
							}
							return publisher.Dispatch(execCtx, td)
						},
					})
				}
			}
		}

		// 4.2 Двойник дня 1X2 (2 самых надёжных матча) — в ЛЮБОЙ игровой день, когда на сегодня >= 4 матчей с кэфами
		if nowUTC.Hour() >= 10 {
			todayMatches, tErr := analytics.FetchUpcomingWindowCandidateMatches(ctx, p.pool, p.leagues, nowUTC.Add(30*time.Minute), nowUTC.Add(18*time.Hour))
			if tErr == nil && len(todayMatches) >= 4 {
				dateKey := 0
				_, _ = fmt.Sscanf(nowUTC.Format("20060102"), "%d", &dateKey)
				alreadyDouble := false
				if p.storage != nil && dateKey > 0 {
					alreadyDouble, _ = p.storage.IsAlreadyPublished(ctx, p.channelID, publisher.PubTypeDouble1X2, 0, dateKey)
				}
				if !alreadyDouble && dateKey > 0 {
					// Проверяем заранее, набираются ли 2 кандидата выше порога (чтобы не ставить заведомо пустую задачу)
					if contexts, eErr := analytics.EnrichCandidatesWith1X2Context(ctx, p.pool, todayMatches, nowUTC); eErr == nil {
						cfg1x2 := analytics.DefaultExpress1X2Config()
						scored := analytics.Evaluate1X2Candidates(contexts, cfg1x2)
						if _, bErr := analytics.BuildDailyDouble1X2(scored, cfg1x2, nil); bErr == nil {
							tasks = append(tasks, PublicationTask{
								ChannelID:       p.channelID,
								BotToken:        p.botToken,
								PublicationType: publisher.PubTypeDouble1X2,
								LeagueID:        0,
								RoundID:         dateKey,
								Title:           fmt.Sprintf("Двойник дня 1X2 (%s, %d матчей в линии)", nowUTC.Format("02.01"), len(todayMatches)),
								ExecuteFunc: func(execCtx context.Context) error {
									var td config.TaskData
									td.Init()
									td.Args = config.LineArgs{
										TaskName: "PublishToTelegram",
										Type:     "double1x2",
										RoundId:  dateKey,
										Publish:  true,
									}
									return publisher.Dispatch(execCtx, td)
								},
							})
						}
					}
				}
			}
		}
	}

	return tasks, nil
}
