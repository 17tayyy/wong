// Package identity gives the brain's packages wong's name, folders and skill; importing it sets them.
package identity

import "github.com/17tayyy/wong/memory/product"

func init() {
	product.Name = "wong"
	product.StateDir = ".wong"
	product.ConfigDir = "wong"
	product.MaintainSkill = "wong:maintain-brain"
	product.ServerNeedsSources = false
	product.SessionShowsUserReminders = true
}
