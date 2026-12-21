package main

import (
	"os"

	"github.com/751836594/gh-prloop/cmd/prloop"
)

func main() {
	os.Exit(prloop.Run(os.Args[1:]))
}
