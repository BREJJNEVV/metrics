package buildinfo

import (
	"fmt"
)

type Info struct {
	Version string
	Date    string
	Commit  string
}

func Print(info Info) {
	fmt.Printf("Build version: %s\n", info.Version)
	fmt.Printf("Build date: %s\n", info.Date)
	fmt.Printf("Build commit: %s\n", info.Commit)
}
