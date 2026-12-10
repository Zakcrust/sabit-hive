//go:build unix

package main

import (
	"bytes"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

// runTagEnv names the environment variable that marks every process of one agent run.
const runTagEnv = "SWARM_RUN_TAG"

// killTree makes cancelling the command's context kill the whole process group, so
// children such as npm or go test do not outlive a stopped or deleted project.
func killTree(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 5 * time.Second
}

// tagRun marks cmd and everything it starts with tag, and makes cancelling it also
// reap tagged processes that left the process group (setsid, nohup, daemons). The
// environment is inherited by descendants even after their parent has exited.
func tagRun(cmd *exec.Cmd, tag string) {
	cmd.Env = append(cmd.Env, runTagEnv+"="+tag)
	killTree(cmd)
	cancel := cmd.Cancel
	cmd.Cancel = func() error {
		err := cancel()
		reapTag(tag)
		return err
	}
}

// reapTag kills every process of the current user whose environment carries tag
// and returns how many it signalled. It never signals the calling process.
func reapTag(tag string) int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	want := []byte(runTagEnv + "=" + tag)
	self := os.Getpid()
	n := 0
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == self {
			continue
		}
		env, err := os.ReadFile("/proc/" + e.Name() + "/environ")
		if err != nil {
			continue
		}
		for _, kv := range bytes.Split(env, []byte{0}) {
			if bytes.Equal(kv, want) {
				if syscall.Kill(pid, syscall.SIGKILL) == nil {
					n++
				}
				break
			}
		}
	}
	return n
}
