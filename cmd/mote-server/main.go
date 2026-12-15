package main

import (
	"os"

	"github.com/zhimoe/mote/internal/cli"
)

func main() {
	args := append([]string{"serve"}, os.Args[1:]...)
	os.Exit(cli.Run(args, os.Stdin, os.Stdout, os.Stderr))
}
