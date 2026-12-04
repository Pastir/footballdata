package press

import "time"

// Article описывает единицу европейской спортивной новости
type Article struct {
	ID            int64     `json:"id"`
	Source        string    `json:"source"`
	LeagueID      *int      `json:"league_id,omitempty"`
	OriginalURL   string    `json:"original_url"`
	OriginalTitle string    `json:"original_title"`
	OriginalLead  string    `json:"original_lead"`
	ImageURL      string    `json:"image_url"`
	SummaryRU     string    `json:"summary_ru"`
	Status        string    `json:"status"` // "draft", "ready", "published", "skipped"
	TGMessageID   *int64    `json:"tg_message_id,omitempty"`
	PublishedAt   time.Time `json:"published_at"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`

	// Внутренний скоринг важности (не сохраняется в БД напрямую)
	HypeScore   int    `json:"hype_score"`
	SourceBadge string `json:"source_badge"`
}

// RSSFeedConfig описывает источник новостей для сбора
type RSSFeedConfig struct {
	Source      string
	DisplayName string
	FlagEmoji   string
	URL         string
	LeagueID    *int
}

// DefaultFeeds возвращает список проверенных европейских чисто футбольных RSS-лент (Топ-5 лиг)
func DefaultFeeds() []RSSFeedConfig {
	eplID := 8
	laligaID := 564
	serieAID := 384
	bundesligaID := 82
	ligue1ID := 301

	return []RSSFeedConfig{
		// Англия / АПЛ и общеевропейский футбол
		{
			Source:      "bbc",
			DisplayName: "BBC Sport Football",
			FlagEmoji:   "🇬🇧",
			URL:         "https://feeds.bbci.co.uk/sport/football/rss.xml",
			LeagueID:    &eplID,
		},
		{
			Source:      "skysports",
			DisplayName: "Sky Sports Football",
			FlagEmoji:   "🇬🇧",
			URL:         "https://www.skysports.com/rss/12040",
			LeagueID:    &eplID,
		},
		{
			Source:      "theguardian",
			DisplayName: "The Guardian Football",
			FlagEmoji:   "🇬🇧",
			URL:         "https://www.theguardian.com/football/rss",
			LeagueID:    &eplID,
		},

		// Испания / Ла Лига и трансферы
		{
			Source:      "marca_laliga",
			DisplayName: "MARCA",
			FlagEmoji:   "🇪🇸",
			URL:         "https://e00-marca.uecdn.es/rss/futbol/primera-division.xml",
			LeagueID:    &laligaID,
		},
		{
			Source:      "marca_fichajes",
			DisplayName: "MARCA Fichajes",
			FlagEmoji:   "🔥",
			URL:         "https://e00-marca.uecdn.es/rss/futbol/mercado-fichajes.xml",
			LeagueID:    &laligaID,
		},
		{
			Source:      "football_espana",
			DisplayName: "Football España",
			FlagEmoji:   "🇪🇸",
			URL:         "https://www.football-espana.net/feed",
			LeagueID:    &laligaID,
		},

		// Италия / Серия А
		{
			Source:      "football_italia",
			DisplayName: "Football Italia",
			FlagEmoji:   "🇮🇹",
			URL:         "https://football-italia.net/feed/",
			LeagueID:    &serieAID,
		},
		{
			Source:      "gazzetta",
			DisplayName: "La Gazzetta dello Sport",
			FlagEmoji:   "🇮🇹",
			URL:         "https://www.gazzetta.it/dynamic-feed/rss/section/Calcio.xml",
			LeagueID:    &serieAID,
		},

		// Германия / Бундеслига
		{
			Source:      "kicker",
			DisplayName: "Kicker Bundesliga",
			FlagEmoji:   "🇩🇪",
			URL:         "https://newsfeed.kicker.de/news/bundesliga",
			LeagueID:    &bundesligaID,
		},
		{
			Source:      "bulinews",
			DisplayName: "Bulinews",
			FlagEmoji:   "🇩🇪",
			URL:         "https://bulinews.com/rss.xml",
			LeagueID:    &bundesligaID,
		},

		// Франция / Лига 1
		{
			Source:      "gffn",
			DisplayName: "Get French Football News",
			FlagEmoji:   "🇫🇷",
			URL:         "https://www.getfootballnewsfrance.com/feed/",
			LeagueID:    &ligue1ID,
		},
		{
			Source:      "rmc_foot",
			DisplayName: "RMC Sport Foot",
			FlagEmoji:   "🇫🇷",
			URL:         "https://rmcsport.bfmtv.com/rss/football/",
			LeagueID:    &ligue1ID,
		},
	}
}

// SourceBadgeFor возвращает красивый бейдж с флагом и названием издания по коду источника.
func SourceBadgeFor(source string) string {
	for _, f := range DefaultFeeds() {
		if f.Source == source {
			return f.FlagEmoji + " " + f.DisplayName
		}
	}
	return source
}

