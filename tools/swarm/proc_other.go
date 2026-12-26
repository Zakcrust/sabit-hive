//go:build !unix

package main

import "os/exec"

func killTree(cmd *exec.Cmd) {}

func tagRun(cmd *exec.Cmd, tag string) { killTree(cmd) }

func reapTag(tag string) int { return 0 }

func reapOrphans() int { return 0 }
