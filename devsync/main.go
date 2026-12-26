// Command devsync is the entrypoint for the devsync CLI.
//
// devsync versions and syncs dotfiles across machines with profile-based
// contexts (work / personal / server), encrypted backup of sensitive
// files, and bidirectional sync with conflict resolution.
package main

import (
	"os"

	"github.com/AdamGabriel1/go-devtools/devsync/cmd"
)

func main() {
	os.Exit(cmd.Execute())
}
