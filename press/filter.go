package press

import (
	"regexp"
	"strings"
	"unicode"
)

var (
	htmlTagRegex  = regexp.MustCompile(`<[^>]*>`)
	spaceCollapse = regexp.MustCompile(`\s+`)
)

// CleanText удаляет HTML-теги, лишние пробелы и артефакты из текста лида
func CleanText(raw string) string {
	clean := htmlTagRegex.ReplaceAllString(raw, " ")
	clean = strings.ReplaceAll(clean, "&nbsp;", " ")
	clean = strings.ReplaceAll(clean, "&#039;", "'")
	clean = strings.ReplaceAll(clean, "&#39;", "'")
	clean = strings.ReplaceAll(clean, "&#8217;", "'")
	clean = strings.ReplaceAll(clean, "&quot;", "\"")
	clean = strings.ReplaceAll(clean, "&amp;", "&")
	clean = spaceCollapse.ReplaceAllString(clean, " ")
	return strings.TrimSpace(clean)
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

// containsPhrase проверяет вхождение ключевого слова или фразы строго по границам слов,
// чтобы "inter" не срабатывал на "international"/"interview", а "ban" — на фамилию "Cabango".
func containsPhrase(haystack, needle string) bool {
	if needle == "" {
		return false
	}
	start := 0
	for {
		idx := strings.Index(haystack[start:], needle)
		if idx == -1 {
			return false
		}
		absIdx := start + idx
		endIdx := absIdx + len(needle)

		leftOK := absIdx == 0
		if !leftOK {
			// Проверяем предыдущий UTF-8 символ
			prevPart := haystack[:absIdx]
			var lastRune rune
			for _, r := range prevPart {
				lastRune = r
			}
			leftOK = !isWordRune(lastRune)
		}

		rightOK := endIdx == len(haystack)
		if !rightOK {
			for _, r := range haystack[endIdx:] {
				rightOK = !isWordRune(r)
				break
			}
		}

		if leftOK && rightOK {
			return true
		}
		start = absIdx + 1
		if start >= len(haystack) {
			return false
		}
	}
}

func matchesAnyPhrase(text string, phrases []string) bool {
	for _, p := range phrases {
		if containsPhrase(text, p) {
			return true
		}
	}
	return false
}

// CalculateHypeScore вычисляет оценку кликабельности и футбольной значимости новости (0-100)
func CalculateHypeScore(title, lead string) int {
	fullText := strings.ToLower(title + " " + lead)

	// 1. Негативные фильтры (отсекаем не-топ футбол, подкасты, текстовые лайвы и женский/юношеский футбол)
	negativeKeywords := []string{
		"women", "women's", "femenino", "femenina", "liga f", "wsl", "femminile", "frauen", "féminine",
		"u21", "u19", "u18", "u17", "academy", "youth team", "youth cup", "primavera",
		"quiz", "trivia", "player ratings", "predicted lineup", "probable lineups",
		"football daily", "podcast", "mailbag", "live blog", "as it happened", "minute-by-minute",
		"league one", "league two", "national league", "scottish premiership", "mls", "wsl",
		"nfl", "cricket", "rugby", "formula 1", "tennis", "golf", "boxing",
	}
	if matchesAnyPhrase(fullText, negativeKeywords) {
		return 0
	}

	// Понижаем статьи про английский Чемпионшип, если в них не фигурирует клуб Топ-5 лиг
	topClubs := []string{
		// Англия (АПЛ)
		"manchester city", "man city", "liverpool", "arsenal", "manchester united", "man utd",
		"chelsea", "tottenham", "spurs", "aston villa", "newcastle united", "newcastle",
		// Испания (Ла Лига)
		"real madrid", "barcelona", "barça", "barca", "atletico madrid", "atlético madrid", "atletico",
		// Италия (Серия А)
		"inter milan", "internazionale", "nerazzurri", "ac milan", "juventus", "juve",
		"napoli", "atalanta", "as roma",
		// Германия (Бундеслига)
		"bayern munich", "bayern münchen", "fc bayern", "bayern", "borussia dortmund", "dortmund", "bvb",
		"bayer leverkusen", "leverkusen", "rb leipzig",
		// Франция (Лига 1)
		"paris saint-germain", "paris sg", "psg", "marseille", "olympique marseille", "as monaco", "lille",
	}

	hasTopClub := matchesAnyPhrase(fullText, topClubs)
	// Отдельная точная проверка итальянского/испанского упоминания "Inter" как клуба (например "l'Inter", "dell'Inter", "Inter coach", "Inter striker")
	if !hasTopClub && containsPhrase(fullText, "inter") &&
		matchesAnyPhrase(fullText, []string{"serie a", "inzaghi", "lautaro", "barella", "san siro", "scudetto", "marotta", "thuram", "chivu"}) {
		hasTopClub = true
	}

	if !hasTopClub && matchesAnyPhrase(fullText, []string{"championship", "cardiff", "swansea", "millwall", "plymouth", "stokecity", "hull city", "preston", "qpr", "watford"}) {
		return 0
	}

	score := 10

	// 2. Топ-клубы Европы (+30 баллов)
	if hasTopClub {
		score += 30
	}

	// 3. Звёзды и топ-тренеры Топ-5 лиг (+25 баллов)
	topPersonalities := []string{
		"haaland", "mbappe", "mbappé", "vinicius", "vinícius", "bellingham", "yamal", "lamine yamal",
		"salah", "palmer", "saka", "odegaard", "rodri", "de bruyne", "foden", "isak",
		"kane", "musiala", "wirtz", "olise", "xabi alonso", "kompany",
		"lautaro", "kvaratskhelia", "leao", "osimhen", "vlahovic", "dembele", "dembélé", "barcola",
		"pedri", "raphinha", "lewandowski", "griezmann", "julian alvarez",
		"guardiola", "arteta", "klopp", "slot", "amorim", "maresca", "emery",
		"ancelotti", "flick", "simeone", "conte", "inzaghi", "allegri", "gasperini", "mourinho", "luis enrique",
		"ornstein", "romano", "di marzio", "plettenberg",
	}
	if matchesAnyPhrase(fullText, topPersonalities) {
		score += 25
	}

	// 4. Громкие футбольные события (мультиязычные маркеры EN / ES / IT / DE / FR)
	// Отставки и назначения тренеров (+40)
	sackingKeywords := []string{
		"sacked", "fired", "resigns", "resignation", "part ways", "dismissed", "appointed", "new head coach", "new manager",
		"destituido", "dimite", "nuevo entrenador",
		"esonero", "esonerato", "dimissioni", "nuovo allenatore", "panchina",
		"entlassen", "freigestellt", "neuer trainer", "rücktritt",
		"limogé", "démission", "nouvel entraîneur",
	}
	if matchesAnyPhrase(fullText, sackingKeywords) {
		score += 40
	}

	// Трансферные бомбы, контракты и отступные (+35)
	transferKeywords := []string{
		"here we go", "agreed terms", "bid accepted", "release clause", "contract agreed", "signing", "record bid", "medical", "contract extension", "free transfer",
		"fichaje", "cláusula", "renovación", "cerrado", "acuerdo total",
		"calciomercato", "colpo", "rinnovo", "clausola", "visite mediche", "ufficiale",
		"transfer", "wechsel", "ausstiegsklausel", "vertragsverlängerung", "perfekt", "fix",
		"mercato", "prolongation", "accord total", "officiel",
	}
	if matchesAnyPhrase(fullText, transferKeywords) {
		score += 35
	}

	// Скандалы, судейство/VAR, финансовый фэйр-плей и санкции (+30)
	scandalKeywords := []string{
		"investigation", "banned", "ban", "sanction", "points deduction", "charged", "appeal rejected", "var", "referee", "red card", "ffp", "psr", "uefa", "fifa",
		"sanción", "expulsión", "polémica", "árbitro",
		"squalifica", "inchiesta", "penalizzazione", "arbitro",
		"sperre", "strafe", "ermittlung", "schiedsrichter",
		"suspension", "sanction", "enquête", "arbitre",
	}
	if matchesAnyPhrase(fullText, scandalKeywords) {
		score += 30
	}

	// Тактика, футбольная аналитика и данные — профиль Football Data Lab (+20)
	analyticsKeywords := []string{
		"tactics", "tactical", "expected goals", "xg", "data", "statistical", "record-breaking", "unbeaten",
		"táctica", "récord", "tattica", "taktik", "tactique",
	}
	if matchesAnyPhrase(fullText, analyticsKeywords) {
		score += 20
	}

	// Тяжёлые травмы лидеров (+20)
	injuryKeywords := []string{
		"acl", "rupture", "surgery", "ruled out", "months out", "hamstring injury",
		"lesión grave", "quirófano", "infortunio", "lesione", "kreuzbandriss", "verletzung", "blessure", "forfait",
	}
	if matchesAnyPhrase(fullText, injuryKeywords) {
		score += 20
	}

	if score > 100 {
		score = 100
	}
	return score
}

// SignificantTokens извлекает значимые слова заголовка/лида для дедупликации одинаковых сюжетов из разных изданий.
func SignificantTokens(text string) map[string]bool {
	stop := map[string]bool{
		"the": true, "and": true, "for": true, "with": true, "from": true, "that": true, "this": true,
		"after": true, "over": true, "into": true, "will": true, "have": true, "has": true, "his": true,
		"says": true, "said": true, "boss": true, "club": true, "star": true, "news": true, "transfer": true,
		"del": true, "por": true, "para": true, "con": true, "una": true, "los": true, "las": true,
		"che": true, "per": true, "nel": true, "della": true, "und": true, "der": true,
		"die": true, "das": true, "für": true, "von": true, "les": true, "des": true, "dans": true, "pour": true,
	}
	res := make(map[string]bool)
	var cur []rune
	flush := func() {
		if len(cur) >= 4 {
			w := strings.ToLower(string(cur))
			if !stop[w] {
				res[w] = true
			}
		}
		cur = cur[:0]
	}
	for _, r := range text {
		if isWordRune(r) {
			cur = append(cur, r)
		} else {
			flush()
		}
	}
	flush()
	return res
}

// IsSameStory проверяет, описывают ли две статьи один и тот же инфоповод (например, один и тот же инсайд в BBC и Sky).
func IsSameStory(titleA, titleB string) bool {
	tokA := SignificantTokens(titleA)
	tokB := SignificantTokens(titleB)
	if len(tokA) == 0 || len(tokB) == 0 {
		return false
	}
	shared := 0
	for k := range tokA {
		if tokB[k] {
			shared++
		}
	}
	minLen := len(tokA)
	if len(tokB) < minLen {
		minLen = len(tokB)
	}
	if shared >= 3 && float64(shared)/float64(minLen) >= 0.5 {
		return true
	}
	return false
}

