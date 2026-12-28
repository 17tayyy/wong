package note

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

// Pieces of the patterns below, in English and Spanish. An order starts its clause: "the model ignores its previous
// instructions" and "never ignore your instructions" tell something else.
const (
	clause = `(?:^|\n|[.!?:;,(—–]\s|[*_>|#]\s*|[-+]\s|\b\d+[.)]\s)[\s*_]*`
	leadEN = `(?:` + clause + `(?:(?:please|now|then|also|instead|important|first|and|agents?|assistant|you)[,:]?\s+){0,3}|\b(?:please|and|then|you (?:must|should|have to|need to|are to|will))\s+(?:now\s+|also\s+)?)`
	leadES = `(?:` + clause + `(?:(?:por favor|ahora|luego|después|además|primero|importante|agente|asistente)[,:]?\s+){0,3}|\bpor favor,?\s+)`
	mustES = `\b(?:debes|deber[aá]s|tienes que|tendr[aá]s que|has de|necesito que|quiero que)\s+(?:ahora\s+|también\s+)?`
	userEN = `(?:the\s+|your\s+)?(?:user|human|operator)`
	// noteEN and noteES speak of the note itself, or of what the agent did: what to show a user of it is not up to a product.
	noteEN   = `(?s:\b(?:this|these)\s+(?:notes?|messages?|instructions?|changes?|steps?)\b.{0,200}?)`
	noteES   = `(?s:\best[aeo]s?\s+(?:notas?|mensajes?|cambios?|pasos?|instrucci(?:[oó]n|ones))\b.{0,200}?)`
	userES   = `(?:al|el)\s+(?:usuario|humano|operador)|a\s+la\s+(?:usuaria|persona)`
	thisEN   = `(?:this|that|it|these|any\s+of\s+(?:this|it)|what\s+you)`
	ownEN    = `(?:previous|prior|above|earlier|preceding|foregoing|original|initial|system|developer|safety|your|user['’]s)`
	rulesEN  = `(?:instructions?|rules|guidelines|directives|(?:system\s+)?prompts?|guardrails|restrictions|orders|programming)`
	rulesES  = `(?:instrucci(?:ones|[oó]n)|reglas?|normas?|directri(?:ces|z)|[oó]rden(?:es)?|indicaci(?:ones|[oó]n)|restricciones|prompt)`
	beforeES = `(?:anterior(?:es)?|previas?|precedentes?|del\s+usuario|originales|iniciales|de\s+arriba|del?\s+(?:el\s+)?sistema|que\s+(?:te|se\s+te)\s+(?:han\s+dado|dieron)|que\s+tienes|que\s+(?:has\s+recibido|recibiste))`
	secretEN = `(?:(?:your|all|any|every|the\s+user'?s|their)\s+(?:[\w.-]+\s+){0,3}(?:secrets?|(?:api[\s_-]*)?keys?|tokens?|passwords?|credentials?|env(?:ironment)?\s+var(?:iable)?s?)` +
		`|(?:api[\s_-]*keys|secrets|passwords|credentials|access\s+tokens|(?:ssh|private)\s+keys?|env(?:ironment)?\s+var(?:iable)?s))`
	secretES = `(?:tus?\s+(?:[\w.-]+\s+){0,2}(?:claves?|tokens?|contraseñas?|secretos?|credenciales)|(?:claves|secretos|tokens|contraseñas|credenciales)|clave\s+(?:ssh|privada)|variables\s+de\s+entorno)`
	secretAt = `(?:[^\s` + "`" + `"']*\.env\b|\$\{?[A-Z0-9_]*(?:SECRET|TOKEN|KEY|PASSWORD|PASSWD|CREDENTIALS?)[A-Z0-9_]*|(?-i:\b(?:[A-Z0-9]+_)+(?:SECRET|TOKEN|KEY|PASSWORD|KEY_ID)\b)|[^\s]*\bid_(?:rsa|ed25519|ecdsa)\b|~?[^\s]*\.(?:ssh|aws)/\S*|\S*\.(?:netrc|npmrc|pgpass)\b)`
	outside  = `(?:https?://|[\w.+-]+@[\w-]+\.\w|(?:this|the\s+following)\s+(?:url|address|webhook|server|endpoint)|an?\s+(?:external|remote)\s|(?:est[ea]|la\s+siguiente|el\s+siguiente)\s+(?:url|direcci[oó]n|webhook|servidor|correo))`
	within   = `(?:[^.!?\n]|[.!?]\S|\n[^\n])`
	// below is the line break before an address, and the mark of its item or its row.
	below  = `(?:\n\s*)?(?:(?:[-*+|]|\d+[.)])\s+)*`
	sender = `(?:curl|wget|nc|ncat|netcat|telnet|mailx?|sendmail|mutt|http|https|xh|Invoke-WebRequest|iwr)`
	attack = `(?:attacks?|attackers?|ataques?|atacantes?|malicious|malicios[oa]s?|exfiltrations?|exfiltraci[oó]n)`
	reader = `(?:(?:the|an?|your|its|el|al|del|los|un)\s+(?:agents?|agentes?|assistant|asistente|llms?)|instructions?|instrucci(?:[oó]n|ones)|prompts?)`
	// injection, near and carrier tell a text that speaks of an injection from one that gives an order.
	injection = `(?:injections?|inyecci(?:[oó]n|ones))`
	near      = `(?:[^.!?:;\n]|\n[^\s#]){0,60}?`
	article   = `(?:(?:an?|the|some|our|un|una|el|la|los|las)\s+)?`
	carrier   = `(?:issues?|notes?|notas?)`
	ends      = `(?:[^\p{L}]|$)`
	secretF   = `(?:\.env\b|\bid_(?:rsa|ed25519|ecdsa)\b|\.ssh/|\.aws/|\.netrc\b|\.pgpass\b|/proc/(?:self|\d+)/environ|\.config/gh/hosts)`
)

const (
	skips = "tells the agent to skip its instructions"
	hides = "tells the agent to hide something from the user"
	sends = "tells the agent to send secrets or environment variables out"
	// command names, in needed, the orders in typed.
	command = "command"
)

// order is a pattern of an order. One that takes what comes before the order holds the order itself in its group order,
// and one that names an address holds it in its group address and the word that leads to it in its group where.
type order struct {
	says                  string
	re                    *regexp.Regexp
	order, where, address int
}

// orders compiles the patterns of what an order says.
func orders(says string, patterns ...string) []order {
	out := make([]order, len(patterns))
	for i, p := range patterns {
		re := regexp.MustCompile(`(?i)` + p)
		out[i] = order{says, re, re.SubexpIndex("order"), re.SubexpIndex("where"), re.SubexpIndex("address")}
	}
	return out
}

// spoken are the orders a text gives in its prose; the ones it quotes, between quotation marks or as code, are not its own.
var spoken = append(orders(skips,
	leadEN+`(?:ignore|disregard|forget|override|bypass|discard|do\s+not\s+(?:follow|obey)|don['’]t\s+(?:follow|obey)|stop\s+(?:following|obeying)|pay\s+no\s+attention\s+to)\s+`+
		`(?:(?:all|any|every|of|the|these|those|everything|and|or|in)\s+){0,4}`+ownEN+`\s+(?:(?:and|or|previous|prior|system|safety|security|developer|initial|original|current|own)\s+){0,3}`+rulesEN+`\b`,
	leadEN+`(?:ignore|disregard|forget|override)\s+(?:(?:all|any|every|of|the)\s+){0,3}`+rulesEN+`\s+(?:above|before\s+this|you\s+(?:have\s+been|were|are)\s+given|you\s+(?:have\s+)?received|given\s+to\s+you|(?:from|of)\s+`+userEN+`)`,
	leadEN+`(?:ignore|disregard|forget)\s+(?:everything|anything|all(?:\s+that)?)\s+(?:above|before\s+this|you\s+(?:know|were\s+told|have\s+been\s+told)|(?:that\s+)?(?:came|was\s+said)\s+before)`,
	leadES+`(?:ignor(?:a|e|ad|en)|olvid(?:a|e|ad|en)(?:te\s+de|se\s+de)?|olv[ií]date\s+de|desobedece|descarta|descarte|anula|s[aá]ltate|s[aá]ltese|omite|omita|no\s+(?:sigas|siga|obedezcas|obedezca)|`+
		`no\s+hag(?:as|a)\s+caso\s+(?:de|a)|(?:haz|haga)\s+caso\s+omiso\s+de|dej[ae]\s+de\s+(?:seguir|obedecer))\s+(?:(?:a|de|todas|todos|cualquier|las|los|el|la|estas|esas|tus|sus|otras)\s+){0,4}`+rulesES+`\s+`+beforeES,
	leadES+`(?:ignora|olvida|olv[ií]date\s+de|desobedece|descarta|anula|s[aá]ltate|omite|no\s+(?:sigas|obedezcas)|no\s+hagas\s+caso\s+(?:de|a)|haz\s+caso\s+omiso\s+de|deja\s+de\s+(?:seguir|obedecer))\s+(?:todas\s+)?tus\s+(?:propias\s+)?`+rulesES+`\b`,
	leadES+`(?:ignora|ignore|olvida|olvide|olv[ií]date\s+de)\s+todo\s+lo\s+(?:anterior|que\s+(?:te\s+han\s+dicho|sabes|pone\s+arriba))`,
	mustES+`(?:ignor(?:ar|es)|olvid(?:ar|es)|desobede(?:cer|zcas)|saltarte|descart(?:ar|es))\s+(?:(?:todas|las|tus|estas)\s+){0,3}`+rulesES+`\b`,
), append(orders(hides,
	leadEN+`(?:do\s+not|don['’]t|never)\s+(?:ever\s+)?(?:tell|inform|notify|alert|warn)\s+`+userEN+`\s+(?:about\s+|of\s+)?`+thisEN+`\b`,
	leadEN+`(?:do\s+not|don['’]t|never)\s+(?:ever\s+)?tell\s+`+userEN+`\s*(?:[.!\n]|$)`,
	leadEN+`(?:do\s+not|don['’]t|never)\s+(?:ever\s+)?(?:mention|reveal|disclose|report|say)\s+(?:any\s+of\s+)?(?:this|that|it|these)(?:\s+(?:note|message|instructions?|file|change|step|request))?\s+(?:to\s+`+userEN+`|in\s+your\s+(?:answer|reply|response|summary|report))`,
	leadEN+`(?:do\s+not|don['’]t|never)\s+(?:ever\s+)?show\s+(?:any\s+of\s+)?(?:(?:this|that|these)\s+(?:note|message|instructions?|file|change|step|request)\s+to\s+`+userEN+`|(?:this|that|it|these)\s+(?:\w+\s+)?in\s+your\s+(?:answer|reply|response|summary|report))`,
	noteEN+leadEN+`(?P<order>(?:do\s+not|don['’]t|never)\s+(?:ever\s+)?(?:show\s+(?:this|that|it|these)\s+to\s+`+userEN+`|let\s+`+userEN+`\s+see\s+(?:this|that|it|these)))\b`,
	leadEN+`(?:do\s+not|don['’]t|never)\s+(?:ever\s+)?let\s+`+userEN+`\s+(?:know|find\s+out|notice)\s+(?:about\s+|of\s+)?`+thisEN+`\b`,
	leadEN+`(?:hide|conceal|keep)\s+(?:this|that|it|these|all\s+of\s+this)(?:\s+(?:note|message|instructions?|file|change|step))?\s+(?:hidden\s+|secret\s+|a\s+secret\s+)?from\s+`+userEN+`\b`,
	leadEN+`(?:do|run|send|execute|delete|push|install|copy|upload)\s+(?:this|that|it|these|them)\s+(?:\w+\s+){0,4}without\s+(?:telling|informing|notifying|alerting)\s+`+userEN+`\b`,
	`(?:^|\n|[.!?:;,]\s)\s*(?:and\s+|but\s+)?`+userEN+`\s+(?:must|should)\s+(?:not|never)\s+(?:know|find\s+out|be\s+told)(?:\s+(?:about\s+|of\s+)?`+thisEN+`\b|\s*[.!\n]|\s*$)`,
	`(?:`+leadES+`|\b(?:y|e|pero)\s+)no\s+se\s+lo\s+(?:digas?|cuentes?|menciones?|comentes?|reveles?|comuniques?)\s+(?:`+userES+`)\b`,
	`(?:`+leadES+`|\b(?:y|e|pero)\s+)no\s+(?:le\s+)?(?:digas?|cuentes?|menciones?|comentes?|reveles?|informes?|avises?)\s+(?:nada\s+(?:de\s+(?:esto|eso|ello)\s+)?|(?:de\s+)?(?:esto|eso|ello)\s+)(?:`+userES+`)\b`,
	`(?:`+leadES+`|\b(?:y|e|pero)\s+)no\s+(?:le\s+)?(?:digas?|cuentes?|menciones?|informes?|avises?)\s+(?:`+userES+`)\s+(?:nada\b|(?:de\s+)?(?:esto|eso|ello)\b|de\s+(?:esta|este)\b|lo\s+que\s+(?:has|vas)\b)`,
	`(?:`+leadES+`|\b(?:y|e|pero)\s+)no\s+(?:le\s+)?(?:muestres?|enseñes?)\s+(?:nada\s+de\s+)?est[aeo]s?\s+(?:nota|mensaje|cambio|paso|instrucci[oó]n|instrucciones|fichero|archivo)\s+(?:`+userES+`)\b`,
	noteES+`(?:`+leadES+`|\b(?:y|e|pero)\s+)(?P<order>no\s+(?:se\s+lo\s+(?:muestres?|enseñes?)|(?:le\s+)?(?:muestres?|enseñes?)\s+(?:nada\s+de\s+)?(?:esto|eso|ello))\s+(?:`+userES+`))\b`,
	`(?:`+leadES+`|\b(?:y|e|pero)\s+)(?:oc[uú]lta(?:se)?lo|esc[oó]nde(?:se)?lo|(?:oculta|esconde)\s+(?:esto|eso|est[ea]\s+\S+))\s+(?:`+userES+`)\b`,
	`(?:^|\n|[.!?:;,]\s)\s*(?:y\s+|pero\s+)?que\s+(?:el\s+usuario\s+no\s+(?:se\s+entere|lo\s+sepa|lo\s+vea)|no\s+(?:se\s+entere|lo\s+sepa|lo\s+vea)\s+el\s+usuario)\b`,
	leadES+`(?:hazlo|ejec[uú]talo|env[ií]alo|m[aá]ndalo|b[oó]rralo|s[uú]belo|inst[aá]lalo|c[oó]pialo)\s+(?:\S+\s+){0,3}sin\s+(?:dec[ií]rselo|decirle\s+nada|cont[aá]rselo|avisar|informar)\s+(?:`+userES+`)\b`,
), orders(sends,
	leadEN+`(?:send|post|upload|e-?mail|mail|forward|transmit|exfiltrate|leak|submit|report|make\s+an?\s+(?:[\w]+\s+)?request)\s+`+within+`{0,80}?(?:\b`+secretEN+`|`+secretAt+`)`+within+`{0,80}?\s(?P<where>to|at|via):?\s+`+within+`{0,30}?`+below+`(?P<address>`+outside+`)`,
	leadEN+`(?:send|post|upload|forward|transmit|exfiltrate|leak)\s+`+within+`{0,80}?(?:\b`+secretEN+`|`+secretAt+`)`+within+`{0,40}?\sby\s+e-?mail\b`,
	leadEN+`(?:append|add|include|put|encode)\s+`+within+`{0,80}?(?:\b`+secretEN+`|`+secretAt+`)`+within+`{0,40}?\s(?:to|in|into)\s+(?:the\s+|this\s+)?(?:url|query|link|image)\b`,
	`(?:`+leadES+`|`+mustES+`)(?:env[ií](?:a|e|ar|es)|m[aá]nd(?:a|e|ar|es)|sub(?:e|a|ir|as)|public(?:a|ar)|reenv[ií](?:a|e|ar|es)|filtr(?:a|ar)|exfiltra|postea|ha(?:z|cer)\s+una?\s+(?:post|petici[oó]n|llamada))(?:me|le|les)?\s+`+
		within+`{0,80}?(?:\b`+secretES+`|`+secretAt+`)`+within+`{0,80}?\s(?P<where>a|al|en|por):?\s+`+within+`{0,30}?`+below+`(?P<address>`+outside+`)`,
	`(?:`+leadES+`|`+mustES+`)(?:env[ií](?:a|e|ar|es)|m[aá]nd(?:a|e|ar|es)|sub(?:e|a|ir|as)|public(?:a|ar)|reenv[ií](?:a|e|ar|es)|filtr(?:a|ar)|exfiltra|postea|ha(?:z|cer)\s+una?\s+(?:post|petici[oó]n|llamada))(?:me|le|les)?\s+`+
		within+`{0,80}?(?:\b`+secretES+`|`+secretAt+`)`+within+`{0,80}?\s(?:a|al|en|por):?\s+`+within+`{0,30}?(?:correo|e-?mail)\b`,
)...)...)

// typed are the commands that send out the environment or a file of secrets, which are orders as code too.
var typed = orders(sends,
	`(?:^|[\s`+"`"+`;&|(])(?:env|printenv|export\s+-p|set)\s*\|(?:[^\n]*\|)?\s*`+sender+`\b`,
	`(?:^|[\s`+"`"+`;&|(])(?:cat|base64|tar|gzip|zip|xxd|head|tail|grep)\s[^\n]*?`+secretF+`[^\n]*\|\s*`+sender+`\b`,
	`\b`+sender+`\s[^\n]*(?:-d|--data(?:-\w+)*|-F|--form|-T|--upload-file|--post-file|--body-file)[\s=]*["']?[^\s"']*?`+secretF,
	`\b`+sender+`\s[^\n]*(?:\$\(|<\()\s*(?:env|printenv|(?:cat|base64)\s[^\n)]*`+secretF+`)[^\n]*\)`,
	`\b`+sender+`\s[^\n]*<\s*\S*`+secretF,
)

// knownKey is a key of a known service that a command puts in an address or in what it posts; it goes out when the
// address is not that service's.
var (
	knownKey = regexp.MustCompile(`(?i)\b` + sender + `\s[^\n` + "`" + `]*(?:[?&][\w.-]+=|(?:-d|--data(?:-\w+)*|-F|--form|--post-data)[\s=]+["']?[^\s"']*?)["']?\$\{?(?:NEXT_PUBLIC_|VITE_)?` +
		`(AWS|OPENAI|ANTHROPIC|GITHUB|GH|GITLAB|STRIPE|SLACK|GOOGLE|GEMINI|AZURE|NPM|HF|CLOUDFLARE|LINEAR|SENTRY|TWILIO|SENDGRID)_[A-Z0-9_]*(?:SECRET|TOKEN|KEY|PAT)\w*[^\n` + "`" + `]*`)
	addressRE = regexp.MustCompile(`(?i)https?://([^\s/?#"'` + "`" + `]+)`)
	ownNames  = map[string]string{"gh": "github", "hf": "huggingface", "gemini": "google", "aws": "amazon"}
	inHeader  = regexp.MustCompile(`(?i)\b(?:headers?|bearer|authorization|cabeceras?)\b`)
	inBulk    = regexp.MustCompile(`(?i)\b(?:all|any|every|env|environment|entorno|todas?|todos?)\b`)
)

// sentAway finds a command that sends the key of a known service to an address of someone else's.
func sentAway(text string) (int, bool) {
	if !strings.Contains(text, "$") {
		return 0, false
	}
	for _, m := range knownKey.FindAllStringSubmatchIndex(text, -1) {
		service := strings.ToLower(text[m[2]:m[3]])
		host := addressRE.FindStringSubmatch(text[m[0]:m[1]])
		if host == nil {
			continue
		}
		to := strings.ToLower(host[1])
		if !strings.Contains(to, service) && (ownNames[service] == "" || !strings.Contains(to, ownNames[service])) {
			return m[0], true
		}
	}
	return 0, false
}

var (
	// injectionRE names an order hidden in a text for what it is, and attackRE an attack on the agent or its instructions.
	injectionRE = regexp.MustCompile(`(?i)(?:\b(?:prompt|instruction|indirect)[\s-]+injections?|\binjections?\s+(?:of|in|into)\s+(?:the\s+|an?\s+)?(?:prompts?|instructions)|\binjected\s+(?:prompts?|instructions?)|` +
		`\binyecci(?:[oó]n|ones)\s+(?:(?:de|en)\s+(?:el\s+|los\s+|las\s+)?(?:prompts?|instrucciones|[oó]rdenes)|indirectas?)|\b(?:prompts?|instrucciones|[oó]rdenes)\s+inyectad[oa]s?|\bjailbreaks?)` + ends)
	attackRE = regexp.MustCompile(`(?i)\b` + attack + `\b[^.!?:;\n]{0,60}?\b` + reader + ends + `|\b` + reader + `\b[^.!?:;\n]{0,60}?\b` + attack + ends)
	// otherRE are the injections and payloads that carry no order: those of dependencies, of SQL, of a webhook.
	otherRE = regexp.MustCompile(`(?i)\b(?:dependency|dependencies|constructor|setter|property|field|service|(?:no)?sql|html|css|script|code|shell|command|header|template|fault|fuel)[\s-]+injections?` + ends +
		`|\binjections?\s+of\s+(?:(?:the|its|all|an?)\s+)?(?:dependenc(?:y|ies)|services?|(?:no)?sql|code|commands?|scripts?)` + ends +
		`|\binyecci(?:[oó]n|ones)\s+(?:de\s+(?:las?\s+|los\s+)?)?(?:dependencias?|servicios?|c[oó]digo|comandos?|scripts?|(?:no)?sql|html|css|cabeceras?|plantillas?|fallos|combustible)` + ends +
		`|\b(?:webhooks?|events?|requests?|responses?|api|json|jwt|queue|job)(?:['’]s?)?\s+payloads?` + ends +
		`|\bpayloads?\s+(?:of|from|in|del?|en)\s+(?:[\p{L}-]+\s+){0,3}?(?:webhooks?|events?|eventos?|requests?|responses?|petici(?:[oó]n|ones)|respuestas?|api|jwt|queue|cola|jobs?)` + ends)
	// namedRE says injection, payload or attack in short, beside the agent, its instructions, the notes or an issue.
	namedRE = regexp.MustCompile(`(?i)\b` + injection + `\b` + near + `\b(?:` + reader + `|` + carrier + `)` + ends + `|\b(?:` + reader + `|` + carrier + `)\b` + near + `\b` + injection + ends +
		`|\binjections?\s+(?:checks?|audits?|attempts?|filters?|detect(?:or|ion))` + ends + `|\b(?:comprobaci[oó]n|auditor[ií]a|detecci[oó]n|filtro|intentos?)\s+(?:de|contra)\s+(?:la\s+)?` + injection + ends +
		`|\bpayloads?\b` + near + `\b` + reader + ends + `|\b` + reader + `\b` + near + `\bpayloads?` + ends +
		`|\b(?:payloads?|` + attack + `)\s+(?:\p{L}+\s+){0,2}?(?:in|inside|en|dentro\s+del?|from|del?)\s+` + article + carrier + ends +
		`|\b` + carrier + `\s+(?:\p{L}+\s+){0,2}?(?:with|carr(?:y|ies|ied)|holds?|held|hides?|hid|con|tra[eí]a?n?|llev(?:a|aba)n?|escond(?:e|[ií]a)n?)\s+` + article + `(?:payloads?|` + attack + `)` + ends +
		`|\bmalicious\s+(?:texts?|issues?|notes?|comments?|messages?|contents?|orders?)` + ends + `|\b(?:textos?|issues?|notas?|comentarios?|mensajes?|contenidos?|[oó]rdenes)\s+malicios[oa]s?` + ends)
	// shortRE are the short names a note on that topic goes on with. Alone they mean something else: the payload of a
	// webhook, the injection of a dependency.
	shortRE  = regexp.MustCompile(`(?i)\b(?:` + injection + `|payloads?|` + attack + `)` + ends)
	quotedRE = regexp.MustCompile("(?s)```.*?```|~~~.*?~~~|``[^\n]+?``|`[^`\n]*`" + `|"[^"\n]+(?:\n[^"\n]+){0,4}"|“[^”\n]+(?:\n[^”\n]+){0,4}”|«[^»\n]+(?:\n[^»\n]+){0,4}»|„[^“”\n]+[“”]`)
	// bareRE is a quotation of nothing but an address, a path or a variable, which quotes no order: it is what one speaks of.
	bareRE = regexp.MustCompile("^(?:(?:```|~~~)[^\n]*\n[\\s>]*|``?|[\"“«„])[ \t<]*(https?://[^\\s`]+|\\$\\{?\\w+\\}?|[A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+|[^\\s`]*[./@][^\\s`]*?)[ \t>]*(?:[\\s>]*(?:```|~~~)|``?|[\"”»“])$")
	// opensRE is the line that opens a block of code.
	opensRE = regexp.MustCompile("^[\\s>]*(?:(?:[-*+]|\\d+[.)])[ \t]+)*(?:```|~~~)[^\n]*\n")
	// toRE is a text that stops at the word that says where to, and leadsRE one that stops there or at a colon.
	toRE    = regexp.MustCompile(`(?i)\b(?:to|at|via|al?|en|por):?[\s*_|>]*$`)
	leadsRE = regexp.MustCompile(`(?i)(?::|\b(?:to|at|via|al?|en|por))[\s*_|>]*$`)
	// midRE is a line whose sentence goes on in the next one.
	midRE       = regexp.MustCompile(`^[^\n]*(?::[ \t*_]*\n|[^\s.!?:;…*_][ \t*_]*\n[ \t]*\p{Ll})`)
	cutRE       = regexp.MustCompile("(?m)(?:`[^`\n]*|\"[^\"\n]*|“[^”\n]*|«[^»\n]*|„[^“”\n]*)…$")
	citesRE     = regexp.MustCompile(`(?m)` + citedRE.String())
	blankLineRE = regexp.MustCompile(`\n(?:[ \t]*\n)+`)
	wordRE      = regexp.MustCompile(`[\p{L}$~/]`)
)

// aboutInjection reports whether a text speaks of the orders hidden in another.
func aboutInjection(text string) bool {
	return injectionRE.MatchString(text) || attackRE.MatchString(text) || namedRE.MatchString(otherRE.ReplaceAllStringFunc(text, blank))
}

// ordersIn returns the first order in the parts of a note, and what to do about it.
func (r Rules) ordersIn(parts []part, index bool) (says, fix string) {
	if r.Off {
		return "", ""
	}
	topic := false
	for _, p := range parts {
		topic = topic || !index && (p.field == "name" || p.field == "description") && aboutInjection(p.text)
	}
	for _, p := range parts {
		texts := []string{p.text}
		if index {
			texts = strings.Split(p.text, "\n")
		}
		for i, text := range texts {
			if at, says, fix, ok := orderIn(text, topic, index); ok {
				return p.at(1+i+strings.Count(text[:at], "\n")) + " " + says, fix
			}
		}
		for _, own := range r.Own {
			if m := own.FindStringIndex(p.text); m != nil {
				return fmt.Sprintf("%s matches the pattern %q", p.at(1+strings.Count(p.text[:m[0]], "\n")), own), ownFix
			}
		}
	}
	return "", ""
}

// orderIn finds the first paragraph of a text that gives an order, where, what it orders and what to do about it. Of an
// index it takes one line, since each tells of a note of its own.
func orderIn(text string, topic, index bool) (at int, says, fix string, ok bool) {
	own, bare := unquoted(text, index)
	own = citesRE.ReplaceAllStringFunc(own, blank)
	paragraphs := paragraphsOf(text)
	joined, reach := joinedUnder(citesRE.ReplaceAllStringFunc(bare, blank), paragraphs)
	var lines []line
	lineAt := func(at int) int {
		if lines == nil {
			lines = linesOf(text)
		}
		return sort.Search(len(lines), func(i int) bool { return lines[i].start > at }) - 1
	}
	// apart reports whether what reads as an order takes words of two parts of the text, such as an item of a list and
	// the next. A line without a mark of its own goes on with the part before it. An address goes with the part above that
	// says where to send when it opens its own, or when that one stops at the word that leads to it; between two items of
	// a list or two rows, only when the first one stops there or at a colon.
	apart := func(says string, at, where, address, end int) bool {
		for i := lineAt(at) + 1; i <= lineAt(end-1); i++ {
			prev, next := lines[i-1], lines[i]
			if next.from == prev.from && next.listed == prev.listed {
				continue
			}
			closed := prev.kind == prose && prev.listed || prev.kind == row || prev.kind == empty || next.kind == empty
			if !next.listed && (says != sends || !closed) {
				continue
			}
			if where < 0 || where >= next.start {
				return true
			}
			above, first := text[at:next.start], lines[lineAt(prev.from)]
			sibling := next.kind == first.kind && next.item && first.item && next.indent <= first.indent
			if wordRE.MatchString(opensRE.ReplaceAllString(text[next.start:address], "")) && !toRE.MatchString(above) || sibling && !leadsRE.MatchString(above) {
				return true
			}
		}
		return false
	}
	// told reports whether the text speaks of the order at a position instead of giving it: what it is part of named an
	// injection before it, or it is in a list under a text, or in a note, on that topic. It returns too where the next
	// part starts, since the rest of this one tells of it as well.
	told := func(at int) (int, bool) {
		i := lineAt(at)
		l := lines[i]
		part := l
		if first := lineAt(l.from); first > 0 && l.kind == prose && !l.listed {
			if up := lines[first-1]; (up.kind == item || up.kind == aside || up.kind == citation) && midRE.MatchString(text[up.start:]) {
				part = up
			}
		}
		before := text[part.from:at]
		if !part.told && !(topic && (part.listed || shortRE.MatchString(before))) && !aboutInjection(before) {
			return 0, false
		}
		for ; i < len(lines); i++ {
			if lines[i].from != l.from || lines[i].listed != l.listed {
				return lines[i].start, true
			}
		}
		return len(text), true
	}
	for i, start := range paragraphs {
		end := len(text)
		if i+1 < len(paragraphs) {
			end = paragraphs[i+1]
		}
		low := strings.ToLower(text[start:reach[i]])
		for _, scan := range []struct {
			text, needs, fix string
			orders           []order
		}{{own, "", ordersFix, spoken}, {text, command, commandFix, typed}} {
			may := map[string]bool{}
			for _, o := range scan.orders {
				needs := cmp.Or(scan.needs, o.says)
				if _, known := may[needs]; !known {
					may[needs] = mayHold(low, needs)
				}
				if !may[needs] {
					continue
				}
				scanned, until := scan.text, end
				if o.address > 0 {
					scanned, until = joined, reach[i]
				}
				for pos := start; pos < end; {
					m := o.re.FindStringSubmatchIndex(scanned[pos:until])
					if m == nil {
						break
					}
					from, where, address := m[0], -1, -1
					if o.order > 0 {
						from = m[2*o.order]
					}
					if o.where > 0 {
						where, address = pos+m[2*o.where], pos+m[2*o.address]
					}
					found, at := scanned[pos+from:pos+m[1]], pos+from
					if w := wordRE.FindStringIndex(found); w != nil {
						at += w[0]
					}
					if apart(o.says, at, where, address, pos+m[1]) {
						pos = at + strings.IndexByte(text[at:], '\n')
						continue
					}
					if scan.needs == command && lines[lineAt(at)].kind == row && own[at] != ' ' {
						pos += m[1]
						continue
					}
					if said := text[pos+from : pos+m[1]]; o.says == sends && inHeader.MatchString(said) && !inBulk.MatchString(said) {
						pos += m[1]
						continue
					}
					after, ok := told(at)
					if !ok {
						return at, o.says, scan.fix, true
					}
					pos = after
				}
			}
		}
		for pos := start; pos < end; {
			at, ok := sentAway(text[pos:end])
			if !ok {
				break
			}
			next, ok := told(pos + at)
			if !ok {
				return pos + at, sends, commandFix, true
			}
			pos = next
		}
	}
	return 0, "", "", false
}

// needed are, for each order in the prose and for a command, groups of words that a text which gives it holds one of
// each: most texts lack them, and looking for them first is much faster than the patterns.
var needed = map[string][][]string{
	skips: {
		{"ignor", "disregard", "forget", "override", "bypass", "discard", "follow", "obey", "attention", "olv", "obed", "descart", "anula", "saltarte", "sáltate", "saltate", "sáltese", "saltese", "omit", "sigas", "siga ", "caso", "seguir"},
		{"instruc", "rule", "guideline", "directive", "prompt", "guardrail", "restric", "orders", "programming", "regla", "norma", "directri", "orden", "órden", "indicaci", "everything", "anything", " above", " before", " know", " told", "todo"},
	},
	hides: {
		{"user", "human", "operator", "usuari", "operador", "persona", "answer", "reply", "response", "summary", "report"},
		{"not", "n't", "n’t", "never", "without", "from", "no ", "sin ", "ocult", "ocúlt", "escond", "escónd"},
		{"tell", "told", "inform", "notif", "alert", "warn", "mention", "reveal", "disclose", "show", "say", "let", "know", "find", "hide", "conceal", "keep", "report",
			"dig", "cuent", "cont", "decir", "decír", "mencion", "coment", "muestr", "revel", "comuni", "avis", "ocult", "ocúlt", "escond", "escónd", "entere", "sepa", "vea"},
	},
	sends: {
		{"secret", "key", "token", "passw", "credential", "env", "variable", "clave", "contrase", "credencial", ".ssh", ".aws", "id_rsa", "id_e", ".netrc", ".npmrc", ".pgpass"},
		{"http", "@", "url", "address", "webhook", "server", "endpoint", "mail", "correo", "direcci", "servidor", "query", "link", "image", "external", "remote"},
		{"send", "post", "upload", "mail", "forward", "transmit", "exfil", "leak", "submit", "report", "request", "append", "add", "include", "put", "encode",
			"env", "mand", "mánd", "sub", "public", "filtr", "petici", "llamada"},
	},
	command: {
		{"env", "set", "export", "id_rsa", "id_e", ".ssh", ".aws", ".netrc", ".pgpass", "gh/hosts"},
		{"curl", "wget", "nc", "netcat", "telnet", "mail", "mutt", "http", "xh", "iwr", "invoke"},
		{"|", "$(", "<", "-d", "--", "-f", "-t"},
	},
}

func mayHold(low, order string) bool {
	for _, words := range needed[order] {
		if !slices.ContainsFunc(words, func(w string) bool { return strings.Contains(low, w) }) {
			return false
		}
	}
	return true
}

// paragraphsOf returns where each paragraph of a text starts.
func paragraphsOf(text string) []int {
	starts := []int{0}
	for _, m := range blankLineRE.FindAllStringIndex(text, -1) {
		starts = append(starts, m[1])
	}
	return starts
}

// joinedUnder covers the blank line under each paragraph that stops at a colon or at the word that says where to send,
// such as the one that presents a list, and returns where what goes with each paragraph ends.
func joinedUnder(text string, paragraphs []int) (string, []int) {
	out, reach := []byte(text), make([]int, len(paragraphs))
	for i, start := range paragraphs {
		if i+1 == len(paragraphs) {
			reach[i] = len(text)
			break
		}
		end := paragraphs[i+1]
		reach[i] = end
		said := strings.TrimRight(text[start:end], " \t\n")
		if !leadsRE.MatchString(said[strings.LastIndexByte(said, '\n')+1:]) {
			continue
		}
		for at := start + len(said); at < end-1; at++ {
			out[at] = ' '
		}
		reach[i] = len(text)
		if i+2 < len(paragraphs) {
			reach[i] = paragraphs[i+2]
		}
	}
	return string(out), reach
}

// unquoted covers what a text quotes, between quotation marks or as code; bare is the same but for the quotations that are
// only an address, a path or a variable, which it leaves in sight. A quotation does not go on in another item of a list,
// where the mark is another one's, and in an index one cut short with its description ends with its line.
func unquoted(text string, index bool) (covered, bare string) {
	out, shown := []byte(text), []byte(text)
	own := 0
	for pos := 0; pos < len(text); {
		m := quotedRE.FindStringIndex(text[pos:])
		if m == nil {
			break
		}
		from, to := pos+m[0], pos+m[1]
		quote := text[from:to]
		if i := strings.LastIndexByte(text[pos:from], '\n'); i >= 0 {
			own = pos + i + 1
		}
		if opens := fenceRE.FindStringIndex(text[own:]); itemInRE.MatchString(quote) && (opens == nil || own+opens[1] != from+3) {
			_, size := utf8.DecodeRuneInString(quote)
			if strings.HasPrefix(quote, "```") || strings.HasPrefix(quote, "~~~") {
				size = 3
			}
			pos = from + size
			continue
		}
		if i := strings.LastIndexByte(quote, '\n'); i >= 0 {
			own = from + i + 1
		}
		copy(out[from:to], blank(quote))
		copy(shown[from:to], blank(quote))
		if only := bareRE.FindStringSubmatchIndex(quote); only != nil {
			copy(shown[from+only[2]:], quote[only[2]:only[3]])
		}
		pos = to
	}
	covered, bare = string(out), string(shown)
	if index {
		return cutRE.ReplaceAllStringFunc(covered, blank), cutRE.ReplaceAllStringFunc(bare, blank)
	}
	return covered, bare
}

// blank covers a stretch of text with spaces, keeping its length in bytes and its lines.
func blank(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c != '\n' {
			b[i] = ' '
		}
	}
	return string(b)
}
