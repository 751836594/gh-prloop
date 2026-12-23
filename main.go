package main

import (
	"os"

	"github.com/junwen-lu/gh-prloop/cmd/prloop"
)

func main() {
	os.Exit(prloop.Run(os.Args[1:]))
}
