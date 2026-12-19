//go:build !windows

package main

import (
	"os"
	"os/exec"
)

func hideBackgroundConsole(cmd *exec.Cmd) {}

func main() { os.Exit(cli(os.Args[1:], os.Stdout, os.Stderr)) }
