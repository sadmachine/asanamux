// Command asanamux runs tickets through an agent workflow in tmux.
package main

import (
	"fmt"
	"os"
)

var version = "dev"

const usage = `usage:
  asanamux version                                 print the version
`

func main() { os.Exit(run(os.Args[1:])) }

func run(args []string) int {
	name := ""
	if len(args) > 0 {
		name = args[0]
	}
	switch name {
	case "version":
		fmt.Println(version)
		return 0
	case "help", "-h", "--help":
		fmt.Print(usage)
		return 0
	default:
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
}
