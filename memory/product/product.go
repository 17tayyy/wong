// Package product is the identity of the binary the brain's packages run in: its name in what they tell the agent
// and write in the brain, the folder of its own state in the brain, the folder of its configuration and the skill
// that maintains the brain. The values below are the defaults; another binary sets its own when it starts, before it
// uses the brain.
package product

var (
	// Name is the product as the agent and the user read it: it starts the messages to the agent ("<Name>: …"), the
	// commands they are told to run ("<Name> note search") and the marks of the MEMORY.md it writes.
	Name = "kamar"
	// StateDir is the folder, inside the brain, where the product keeps its own state out of the brain's git.
	StateDir = ".kamar"
	// ConfigDir is the folder, under the user's configuration folder, of the product's configuration.
	ConfigDir = "kamar"
	// MaintainSkill is the skill that maintains the brain, as an agent that takes the product's plugin knows it.
	MaintainSkill = "kamar:maintain-brain"
	// ServerNeedsSources says whether the product's server refuses a new note of a kind that cites when it has no sources.
	ServerNeedsSources = true
	// SessionShowsUserReminders says whether a session starts with the reminders for the user beside the agent's; a
	// product that shows them to the user somewhere else turns it off.
	SessionShowsUserReminders = true
)
