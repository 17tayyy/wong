package shelfindex

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/17tayyy/wong/memory/note"
	"github.com/17tayyy/wong/memory/product"
)

func entry(name, description string, kind note.Kind, tags ...string) Entry {
	n := note.New(name, description, kind, "project:acme", "Body.\n")
	n.Tags = tags
	return Entry{File: name + ".md", Note: n}
}

func search(rest int) string {
	more := fmt.Sprintf("%d more notes", rest)
	if rest == 1 {
		more = "1 more note"
	}
	return "## Search\n" + more + ": search_notes or `" + product.Name + " note search <words>`; those on a file come as you touch it.\n"
}

const coreLead = "## Core\n"

func TestTheIndexHasTheCoreTheShelfsTagsAndHowToSearchIt(t *testing.T) {
	local := entry("only-here", "Kept on this computer", note.Preference)
	local.Note.Visibility = note.Local
	spaced := entry("x", "Run Python with uv", note.Preference)
	spaced.Note.Name, spaced.File = "Python: use uv", "python-use-uv.md"
	scoped := entry("sql-style", "Upper-case SQL keywords", note.Preference, "sql")
	scoped.Note.AppliesTo = []string{"*.sql"}
	got := Build("", []Entry{
		entry("deploy-flow", "How it ships", note.Project, "deploy"),
		spaced,
		entry("retries", "Charges   are\nnot retried", note.Pitfall, "billing"),
		entry("stripe", "Why billing moved to Stripe", note.Decision, "billing"),
		local,
		scoped,
		entry("ask-first", "Ask before   deploying", note.Preference),
	}, 0)
	want := writeMark(DefaultMaxBytes) + "\n" + coreLead +
		"- ask-first — Ask before deploying\n- Python: use uv (python-use-uv.md) — Run Python with uv\n" +
		"## Tags\nThe other notes, by tag: billing (2), deploy (1), sql (1)\n" + search(4)
	if got != want {
		t.Errorf("index =\n%s\nwant\n%s", got, want)
	}
	if again := Build(got, []Entry{entry("retries", "Charges are not retried", note.Pitfall)}, 0); again != writeMark(DefaultMaxBytes)+"\n"+search(1) {
		t.Errorf("the index of a shelf left with one pitfall =\n%s", again)
	}
	if empty := Build(got, nil, 0); empty != "" {
		t.Errorf("the index of a shelf with no notes = %q", empty)
	}
}

func TestTheCoreKeepsTheOrderItsIndexGivesIt(t *testing.T) {
	first, second, third := entry("ask-first", "Ask before deploying", note.Preference), entry("use-uv", "Run Python with uv", note.Preference), entry("short-commits", "One line commits", note.Preference)
	notes := []Entry{first, second, third, entry("retries", "Charges are not retried", note.Pitfall)}
	index := Build("# Mine\n\nWritten by hand.\n", notes, 0)
	if names(Core(index, notes)) != "ask-first short-commits use-uv" {
		t.Fatalf("a new core is not by name:\n%s", index)
	}
	ordered := Build(WithCore(index, []Entry{second, first}, nil), notes, 0)
	if names(Core(ordered, notes)) != "use-uv ask-first short-commits" || !strings.HasPrefix(ordered, "# Mine\n\nWritten by hand.\n\n"+writeMark(DefaultMaxBytes)+"\n"+coreLead+"- use-uv — Run Python with uv\n- ask-first") {
		t.Errorf("the core does not take the order given, the notes it leaves out after:\n%s", ordered)
	}
	if Build(ordered, notes, 0) != ordered {
		t.Error("written again, the core lost its order")
	}
	added := entry("plain-words", "Plain words in the product", note.Preference)
	if got := Core(Build(ordered, append(notes, added), 0), append(notes, added)); names(got) != "use-uv ask-first short-commits plain-words" {
		t.Errorf("a new preference does not go after the ordered ones: %s", names(got))
	}
	mapped := Build(WithMap(ordered, "## Map\n- **Deploys** (2 notes): How it ships"), notes, 0)
	if again := Build(WithCore(mapped, []Entry{first, second, third}, nil), notes, 0); Map(again) != Map(mapped) || names(Core(again, notes)) != "ask-first use-uv short-commits" || Hand(again) != "# Mine\n\nWritten by hand." {
		t.Errorf("ordering the core lost the map or what a person wrote:\n%s", again)
	}
}

func TestTheIndexListsTheNotesTheSessionsReadMostAsFarAsTheyFit(t *testing.T) {
	long := strings.Repeat("a description far longer than an index line should take, ", 3)
	pref := entry("ask-first", "Ask before deploying", note.Preference)
	var read []Entry
	notes := []Entry{pref}
	for i := range 400 {
		e := entry(fmt.Sprintf("pitfall-%03d", i), long, note.Pitfall, "billing")
		notes = append(notes, e)
		if i%2 == 1 {
			read = append(read, e)
		}
	}
	slices.Reverse(read)
	index := Build(WithCore("# Mine\n\nWritten by hand.\n", []Entry{pref}, append(read, pref)), notes, 0)
	if len(index) > DefaultMaxBytes || strings.Count(index, "\n") > MaxLines {
		t.Fatalf("the index takes %d bytes:\n%s", len(index), index)
	}
	// Names alone list more of them than names with a short description.
	listed := MostRead(index, notes)
	if len(listed) < 30 || len(listed) == len(read) || names(listed) != names(read[:len(listed)]) {
		t.Fatalf("the most read are not listed in their order, as far as they fit (%d of %d):\n%s", len(listed), len(read), index)
	}
	if !strings.HasPrefix(index, "# Mine\n\nWritten by hand.\n\n"+writeMark(DefaultMaxBytes)+"\n## Core\n- ask-first — Ask before deploying\n## Most read\n- pitfall-399\n- pitfall-397\n") ||
		!strings.Contains(index, search(400-len(listed))) {
		t.Errorf("index =\n%s", index)
	}
	if again := Build(index, notes, 0); again != index {
		t.Errorf("written again, the index changed:\n%s", again)
	}
	if gone := Build(index, slices.DeleteFunc(slices.Clone(notes), func(e Entry) bool { return e.Note.Name == "pitfall-399" }), 0); strings.Contains(gone, "pitfall-399") ||
		!strings.Contains(gone, "## Most read\n- pitfall-397\n") {
		t.Errorf("a note gone stays among the most read:\n%s", gone)
	}
}

func names(es []Entry) string {
	var out []string
	for _, e := range es {
		out = append(out, e.Note.Name)
	}
	return strings.Join(out, " ")
}

func TestAnIndexOfManyNotesKeepsToItsSize(t *testing.T) {
	long := strings.Repeat("a description far longer than an index line should take, ", 4)
	var entries []Entry
	for i := range 30 {
		entries = append(entries, entry(fmt.Sprintf("pref-%02d", i), long, note.Preference, "kept"))
	}
	kinds := []note.Kind{note.Pitfall, note.Decision, note.Project}
	for i := range 270 {
		entries = append(entries, entry(fmt.Sprintf("other-%03d", i), long, kinds[i%3], fmt.Sprintf("topic-%d", i%7)))
	}
	got := Build("# My notes\n\nRead the pitfalls first.\n", entries, 0)
	if len(got) > DefaultMaxBytes || strings.Count(got, "\n") > MaxLines {
		t.Fatalf("the index takes %d bytes and %d lines, over %d and %d", len(got), strings.Count(got, "\n"), DefaultMaxBytes, MaxLines)
	}
	if !strings.HasPrefix(got, "# My notes\n\nRead the pitfalls first.\n\n<!--") {
		t.Errorf("what a person wrote is not on top:\n%s", got)
	}
	for i := range 30 {
		if !strings.Contains(got, fmt.Sprintf("\n- pref-%02d — a description", i)) {
			t.Errorf("pref-%02d is not in the core:\n%s", i, got)
		}
	}
	if strings.Contains(got, "- other-") || !strings.Contains(got, "topic-0 (39)") || !strings.Contains(got, search(270)) {
		t.Errorf("the notes out of the core are listed, or not summed up by tag:\n%s", got)
	}
	for i := range 150 {
		entries = append(entries, entry(fmt.Sprintf("more-pref-%03d", i), long, note.Preference))
	}
	small := Build(got, entries, MinMaxBytes)
	if len(small) > MinMaxBytes || !strings.Contains(small, "up to 2048 bytes") || MaxOf(small) != MinMaxBytes {
		t.Fatalf("an index of up to 2 KB takes %d bytes:\n%s", len(small), small)
	}
	if !strings.Contains(small, "\n- pref-00\n") || !strings.HasSuffix(small, search(450-strings.Count(small, "\n- "))) || strings.Count(small, "\n- ") >= 180 {
		t.Errorf("a core that does not fit by name is not cut, and said so, before how to search:\n%s", small)
	}
	if again := Build(small, entries, 0); again != small {
		t.Errorf("written again, the index does not keep the size it was written to:\n%s", again)
	}
}

func TestWhatAPersonWroteInTheIndexStaysOnTop(t *testing.T) {
	old := "# Memory Index\n\nRead [the guide](https://example.com/guide.md) before a deploy.\n\n" +
		"## Work\n- [Deploy](deploy-flow.md) · [Uv](use-uv.md) — two notes\n- [Gone](gone.md) — a note no longer there\n\n" +
		"## Team\n- Ana reviews the billing code\n- [Docs](docs/team.md) — lines of notes go\n\n## Empty\n"
	notes := []Entry{entry("use-uv", "Run Python with uv", note.Preference), entry("deploy-flow", "How it ships", note.Project)}
	got := Build(old, notes, 0)
	want := "# Memory Index\n\nRead [the guide](https://example.com/guide.md) before a deploy.\n\n## Team\n- Ana reviews the billing code\n\n" +
		writeMark(DefaultMaxBytes) + "\n" + coreLead + "- use-uv — Run Python with uv\n" + search(1)
	if got != want {
		t.Errorf("index =\n%s\nwant\n%s", got, want)
	}
	if again := Build(got, notes, 0); again != got {
		t.Errorf("written again, the index changed:\n%s", again)
	}
	edited := strings.Replace(got, "## Team\n", "## Team\n- Luis owns the deploys\n", 1) + "- [Added by hand](added.md) — under the generated part\n"
	if again := Build(edited, notes, 0); again != strings.Replace(got, "## Team\n", "## Team\n- Luis owns the deploys\n", 1) {
		t.Errorf("a line added above the generated part does not stay, or one below it does:\n%s", again)
	}
}

func TestWhatAPersonWroteIsCutWhenItLeavesNoRoomWithinTheSize(t *testing.T) {
	var hand strings.Builder
	hand.WriteString("# My notes\n")
	for i := range 300 {
		fmt.Fprintf(&hand, "Line %d written by hand, about something the agent should know before it starts.\n", i)
	}
	notes := []Entry{entry("ask-first", "Ask before deploying", note.Preference, "deploy"), entry("deploy-flow", "How it ships", note.Project, "deploy")}
	got := Build(hand.String(), notes, 0)
	if len(got) > DefaultMaxBytes || strings.Count(got, "\n") > MaxLines {
		t.Fatalf("the index takes %d bytes and %d lines, over %d and %d:\n%s", len(got), strings.Count(got, "\n"), DefaultMaxBytes, MaxLines, got)
	}
	if !strings.HasPrefix(got, "# My notes\nLine 0 written by hand") || !regexp.MustCompile(`\n<!-- `+regexp.QuoteMeta(product.Name)+` cut \d+ lines written here`).MatchString(got) {
		t.Errorf("the start of what a person wrote is not kept, or the cut is not said:\n%s", got)
	}
	if !strings.Contains(got, "\n"+coreLead+"- ask-first — Ask before deploying\n") || !strings.Contains(got, search(1)) {
		t.Errorf("the notes have no room left:\n%s", got)
	}
	if hand := got[:strings.Index(got, "<!-- "+product.Name+" writes")]; len(hand) > DefaultMaxBytes/2 {
		t.Errorf("what a person wrote takes %d bytes, over half the index", len(hand))
	}
	if again := Build(got, notes, 0); again != got {
		t.Errorf("written again, the cut index changed:\n%s", again)
	}
	if more := Build(got, append(notes, entry("use-uv", "Run Python with uv", note.Preference, "python")), 0); len(more) > DefaultMaxBytes {
		t.Errorf("with one more note the cut index takes %d bytes", len(more))
	} else if n := strings.Count(more, "<!-- "+product.Name+" cut "); n != 1 {
		t.Errorf("the cut is said %d times:\n%s", n, more)
	}
}

func TestAMidSizedTextByHandStaysWholeWhileTheNotesFit(t *testing.T) {
	var hand strings.Builder
	hand.WriteString("# My notes\n")
	for i := range 50 {
		fmt.Fprintf(&hand, "Line %d written by hand, about something the agent should know before it starts.\n", i)
	}
	notes := []Entry{entry("ask-first", "Ask before deploying", note.Preference), entry("use-uv", "Run Python with uv", note.Preference)}
	got := Build(hand.String(), notes, 0)
	if !strings.HasPrefix(got, strings.TrimSpace(hand.String())+"\n\n<!-- "+product.Name+" writes") || strings.Contains(got, product.Name+" cut") {
		t.Errorf("a text by hand of %d bytes, over half the index, was cut though the notes fit:\n%s", hand.Len(), got)
	}
	if len(got) > DefaultMaxBytes || !strings.Contains(got, "\n- ask-first — Ask before deploying\n") || !strings.Contains(got, "\n- use-uv — Run Python with uv\n") {
		t.Errorf("index of %d bytes =\n%s", len(got), got)
	}
}

func TestTheMapOfTheShelfStaysAsTheIndexIsWrittenAgain(t *testing.T) {
	topics := MapOf([]Topic{{Name: "Deploys", Summary: "In what   order it ships", Notes: 2}, {Name: "Billing", Summary: "Why Stripe", Notes: 1}, {Name: " "}}, 1000)
	if topics != "## Map\n- **Deploys** (2 notes): In what order it ships\n- **Billing** (1 note): Why Stripe" {
		t.Fatalf("map =\n%s", topics)
	}
	notes := []Entry{entry("ask-first", "Ask before deploying", note.Preference), entry("retries", "Charges are not retried", note.Pitfall)}
	index := Build(WithMap("# Mine\n\nWritten by hand.\n", topics), notes, 0)
	if index != "# Mine\n\nWritten by hand.\n\n"+writeMark(DefaultMaxBytes)+"\n"+coreLead+"- ask-first — Ask before deploying\n"+mark().mapStart+"\n"+topics+"\n"+mapEnd+"\n"+search(1) {
		t.Errorf("index =\n%s", index)
	}
	if Hand(index) != "# Mine\n\nWritten by hand." || Map(index) != topics {
		t.Errorf("hand = %q, map = %q", Hand(index), Map(index))
	}
	again := Build(index, append(notes, entry("deploy-flow", "How it ships", note.Decision)), 0)
	if Map(again) != topics || !strings.Contains(again, search(2)) {
		t.Errorf("written again, the index =\n%s", again)
	}
	if Build(again, notes, 0) != index {
		t.Error("the index is not the same from the same notes")
	}
	other := WithMap(again, "## Map\n- **Billing** (1 note): Why Stripe")
	if Map(other) != "## Map\n- **Billing** (1 note): Why Stripe" || strings.Count(other, mark().mapStart) != 1 {
		t.Errorf("a new map =\n%s", other)
	}
	if gone := Build(WithMap(again, ""), notes, 0); strings.Contains(gone, mark().mapStart) || strings.Contains(gone, "Deploys") || strings.Contains(gone, "## Tags") {
		t.Errorf("without its map, and with no tags to show =\n%s", gone)
	}
	tagged := append(notes, entry("refunds", "Refunds go by hand", note.Pitfall, "billing"))
	tight := Build(WithMap("", strings.Repeat("- **x** (1 note): y\n", 200)), tagged, MinMaxBytes)
	if strings.Contains(tight, mark().mapStart) || !strings.Contains(tight, "- ask-first") || !strings.Contains(tight, "## Tags\nThe other notes, by tag: billing (1), no tag (1)\n") {
		t.Errorf("a map that leaves no room for the core stayed, or the tags do not stand in for it:\n%s", tight)
	}
}

func TestAnotherProductWritesAndReadsItsOwnMarks(t *testing.T) {
	was := product.Name
	product.Name = "acme-notes"
	defer func() { product.Name = was }()

	notes := []Entry{entry("ask-first", "Ask before deploying", note.Preference), entry("retries", "Charges are not retried", note.Pitfall)}
	got := Build("# Mine\n\nWritten by hand.\n", notes, 3000)
	if !strings.Contains(got, "\n<!-- acme-notes writes the rest of this file from the notes, up to 3000 bytes;") ||
		!strings.Contains(got, "`acme-notes note search <words>`") || MaxOf(got) != 3000 {
		t.Fatalf("the index does not carry the product's marks, or they are not read back (%d):\n%s", MaxOf(got), got)
	}
	if again := Build(got, notes, 0); again != got {
		t.Errorf("written again, the index changed:\n%s", again)
	}
	with := WithMap(got, "## Map\n- **Deploys** (1 note): Ask first")
	if !strings.Contains(with, "<!-- acme-notes's librarian writes this map") || Map(with) != "## Map\n- **Deploys** (1 note): Ask first" {
		t.Errorf("the map is not the product's:\n%s", with)
	}
}
