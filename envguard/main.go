// Command envguard encrypts .env files per environment using age, runs commands
// with secrets injected into the child process environment (never touching
// disk), and keeps a local audit log.
package main

import (
	"os"

	"github.com/AdamGabriel1/go-devtools/envguard/cmd"
)

func main() {
	os.Exit(cmd.Execute())
}
