//go:build !windows

package main

import "os/exec"

func hideProbe(c *exec.Cmd) {}
func main()                 {}
