package main

import (
	"cmp"
	"os"
	"path/filepath"
	"runtime/debug"

	"github.com/spf13/cobra"

	_ "github.com/17tayyy/wong/internal/identity"
)

func main() {
	if err := newRootCmd().Execute(); err != nil {
		os.Exit(1)
	}
}

func newRootCmd() *cobra.Command {
	home, _ := os.UserHomeDir()
	root := &cobra.Command{
		Use:   "wong",
		Short: "An external brain for coding agents.",
		Long: "An external brain for coding agents.\n\n" +
			"Start on each machine with wong setup: it asks whether to sync the brain with wong cloud,\n" +
			"with a server of your own, or with none. wong setup <server-url> skips the question.",
		Version:      version(),
		SilenceUsage: true,
	}
	brain := root.PersistentFlags().String("brain", cmp.Or(os.Getenv("WONG_BRAIN"), filepath.Join(home, ".wong")), "brain directory (or WONG_BRAIN)")
	root.AddCommand(newSetupCmd(home, brain), newImportCmd(home, brain), newCheckCmd(brain), newLinkCmd(home, brain), newNoteCmd(home, brain),
		newTagsCmd(brain), newObsidianCmd(brain), newTidyCmd(brain), newSkillsCmd(home, brain), newServeCmd(), newRemoteCmd(), newOpenCmd(brain), newTasksCmd(brain), newMCPCmd(brain), newHookCmd(home, brain), newKeysCmd(brain), newMoveCmd(brain),
		newPrecheckCmd(home, brain), newGitHubAppCmd(), newEvalCmd(brain), newReminderCmd(brain), newLibrarianCmd(brain))
	root.AddCommand(newSyncCmds(brain)...)
	return root
}

// release is the version a release build sets with -ldflags "-X main.release=v1.2.3".
var release string

func version() string {
	if release != "" {
		return release
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "dev"
}
