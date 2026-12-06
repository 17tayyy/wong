package note

import (
	"regexp"
	"strings"
)

// Cited reports whether a note of this kind must say in sources what it relies on: a pitfall, a decision or a
// reference is only worth keeping while it is true, and the brain's tool can only tell that from its sources.
func Cited(k Kind) bool {
	return k == Pitfall || k == Decision || k == Reference
}

var (
	// statePhrases are how a text says how work stands, in Spanish and English: what is under way, not deployed
	// yet, or left to do next.
	statePhrases = regexp.MustCompile(`(?i)(?:^|[^\p{L}])(en marcha|en curso|a medias|sin desplegar|por desplegar|sin mergear|por mergear|` +
		`pendiente de (?:desplegar|mergear|hacer|revisar)|pr[oó]ximos? pasos?|siguientes? pasos?|queda por hacer|quedan por hacer|` +
		`in progress|under way|underway|work in progress|not (?:yet )?deployed|not (?:yet )?merged|to be deployed|still to do|` +
		`next steps?|left to do)(?:[^\p{L}]|$)`)
	isoDate = regexp.MustCompile(`\b20\d\d-[01]\d-[0-3]\d\b`)
	// planWords, on a line with a date, make it a plan: a verb in the future or of a schedule, of what is to happen then.
	planWords = regexp.MustCompile(`(?i)(?:^|[^\p{L}])(haremos|har[eé]|se har[aá]n?|saldr[aá]n?|se desplegar[aá]n?|desplegaremos|` +
		`previst[oa]s? para|planead[oa]s? para|planificad[oa]s? para|programad[oa]s? para|` +
		`scheduled for|scheduled on|planned for|due on|due by|will ship|will land|will be (?:deployed|released|done|merged))(?:[^\p{L}]|$)`)
)

// State says how a note without sources tells how work stands, which lives in the issue tracker, git and the server,
// not in the brain: the phrase that gives it away, or "" when it does not, or has sources to check it by.
func State(n *Note) string {
	if n == nil || len(n.Sources) > 0 {
		return ""
	}
	text := WithoutCode(n.Description + "\n" + n.Body)
	if m := statePhrases.FindStringSubmatch(text); m != nil {
		return strings.ToLower(m[1])
	}
	for _, line := range strings.Split(text, "\n") {
		if !isoDate.MatchString(line) {
			continue
		}
		if m := planWords.FindStringSubmatch(line); m != nil {
			return "a plan with a date (" + strings.ToLower(m[1]) + " … " + isoDate.FindString(line) + ")"
		}
	}
	return ""
}
