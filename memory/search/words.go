package search

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Words are the words of a text as the search compares them: lowered, without accents, of two letters or more but
// the commonest of Spanish and English, cut to a stem shared by their near forms. A word in camelCase also gives its
// parts. A word repeats as often as the text says it.
func Words(text string) []string {
	var out []string
	for _, raw := range strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		parts := camelParts(raw)
		if len(parts) > 1 {
			parts = append(parts, raw)
		}
		for _, p := range parts {
			w := Fold(p)
			if utf8.RuneCountInString(w) < 2 || stopwords[w] {
				continue
			}
			out = append(out, Stem(w))
		}
	}
	return out
}

func camelParts(w string) []string {
	var parts []string
	start := 0
	runes := []rune(w)
	for i := 1; i < len(runes); i++ {
		if unicode.IsUpper(runes[i]) && unicode.IsLower(runes[i-1]) {
			parts = append(parts, string(runes[start:i]))
			start = i
		}
	}
	return append(parts, string(runes[start:]))
}

// Fold lowers a text and drops its accents, so that a word matches however it was written.
func Fold(s string) string {
	s = strings.ToLower(s)
	for _, r := range s {
		if r >= utf8.RuneSelf {
			return strings.Map(func(r rune) rune {
				if f, ok := plain[r]; ok {
					return f
				}
				return r
			}, s)
		}
	}
	return s
}

var plain = map[rune]rune{}

func init() {
	for base, accented := range map[rune]string{
		'a': "áàäâãåā", 'e': "éèëêē", 'i': "íìïîī", 'o': "óòöôõō", 'u': "úùüûū", 'n': "ñ", 'c': "ç", 'y': "ýÿ",
	} {
		for _, r := range accented {
			plain[r] = base
		}
	}
}

// suffixes are the endings Stem cuts, longest first: Spanish and English plurals, verb forms and those that make
// nouns and adverbs, so that migración, migraciones, migration and migrations share migr.
var suffixes = []string{
	"amientos", "imientos", "amiento", "imiento", "aciones", "iciones", "ations", "itions", "ciones", "siones", "idades",
	"acion", "icion", "ation", "ition", "mente", "ments", "ables", "ibles", "tions", "sions", "iendo", "ating", "idad", "ment",
	"ness", "able", "ible", "ings", "cion", "sion", "tion", "edly", "ados", "adas", "idos", "idas", "ando", "ates", "ated",
	"ies", "ing", "ado", "ada", "ido", "ida", "ate", "ar", "ed", "es", "s",
}

func init() {
	slices.SortStableFunc(suffixes, func(a, b string) int { return len(b) - len(a) })
}

// minStem is how many letters a stem keeps at least.
const minStem = 3

// Stem cuts a folded word to a stem its near forms share, in Spanish or English. Words of three letters or fewer, such
// as git, api or ci, and numbers stay whole.
func Stem(w string) string {
	if len(w) <= minStem || strings.IndexFunc(w, func(r rune) bool { return !unicode.IsDigit(r) }) < 0 {
		return w
	}
	for _, s := range suffixes {
		if rest, ok := strings.CutSuffix(w, s); ok && utf8.RuneCountInString(rest) >= minStem {
			w = rest
			break
		}
	}
	if n := len(w); n > minStem && strings.ContainsRune("aeoy", rune(w[n-1])) {
		w = w[:n-1]
	}
	if n := len(w); n > minStem && w[n-1] == w[n-2] && !strings.ContainsRune("aeiou", rune(w[n-1])) {
		w = w[:n-1]
	}
	return w
}

var stopwords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`
		an the and or but nor of to in on at by for with from into onto as is are was were be been being am do does did
		done have has had having it its this that these those there here then than so if not no we you your yours he she
		they them their theirs our ours us me my mine will would should could can may might must shall what which who
		whom whose when where why how all any each both few more most other some such only own same too very just also
		about over after before again once up down out off under above between through during while until because
		against per via let lets get got gets like want need make made much many says said
		el la los las un una unos unas de del al lo le les se su sus mi mis tu tus nos os te ti si ya ni que en con por
		para sin sobre entre tras desde hasta hacia es son fue fueron era eran ser estar esta este esto estos estas ese
		esa eso esos esas aquel aquella muy mas pero como cuando donde porque pues aunque mientras sino tambien todo todos
		toda todas otro otra otros otras cada solo hay han ha he has hemos haber tiene tienen tener hace hacen hacer
		puede pueden debe deben sea sean algo nada antes despues ahora mismo misma igual segun ella ellos ellas yo el
		cual cuales quien quienes ese asi aqui alli sigue siguen estan sera seria tan`) {
		stopwords[Fold(w)] = true
	}
}
