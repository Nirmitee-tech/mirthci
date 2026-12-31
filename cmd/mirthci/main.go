// Command mirthci keeps a Mirth Connect or Open Integration Engine server in
// step with Git.
package main

import (
	"os"

	"github.com/Nirmitee-tech/mirthci/internal/cli"
)

func main() { os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr, os.Getenv)) }
