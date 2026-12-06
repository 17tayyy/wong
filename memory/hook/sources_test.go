package hook

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/17tayyy/wong/memory/product"
)

func TestNoteWrittenSaysTheServerNeedsSourcesOnlyWhenItDoes(t *testing.T) {
	env, _ := newEnv(t)
	p := filepath.Join(env.Brain, "projects", "acme", "retries.md")
	write(t, p, "---\nname: retries\ndescription: Stripe retries webhooks\nkind: pitfall\nscope: project:acme\ntags: [billing]\n---\n"+
		"Stripe retries a webhook it did not get a 200 for.\n")
	in := Input{ToolName: "Write"}
	in.ToolInput.FilePath = p
	server := product.Name + "'s server does not take a new one without them"
	defer func(was bool) { product.ServerNeedsSources = was }(product.ServerNeedsSources)

	for _, needs := range []bool{true, false} {
		product.ServerNeedsSources = needs
		var out struct{ Decision, Reason string }
		if err := json.Unmarshal([]byte(NoteWritten(in, env)), &out); err != nil || out.Decision != "block" ||
			!strings.Contains(out.Reason, "add `sources`: a pitfall needs what it relies on, so "+product.Name+" notices when it stops being true") ||
			strings.Contains(out.Reason, server) != needs {
			t.Errorf("ServerNeedsSources %v: %+v, %v", needs, out, err)
		}
	}
}
