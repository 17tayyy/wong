package identity

import (
	"testing"

	"github.com/17tayyy/wong/memory/product"
)

func TestWongsIdentity(t *testing.T) {
	if product.Name != "wong" || product.StateDir != ".wong" || product.ConfigDir != "wong" || product.MaintainSkill != "wong:maintain-brain" || product.ServerNeedsSources || !product.SessionShowsUserReminders {
		t.Errorf("product = %q %q %q %q %v %v", product.Name, product.StateDir, product.ConfigDir, product.MaintainSkill, product.ServerNeedsSources, product.SessionShowsUserReminders)
	}
}
