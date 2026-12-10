//go:build unix

package main

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

func waitDead(pid int) bool {
	for i := 0; i < 50; i++ {
		// A killed child of this test may linger as a zombie until reaped by init.
		if b, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output(); err != nil || strings.HasPrefix(strings.TrimSpace(string(b)), "Z") {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

// A process that leaves the group with setsid is not reached by the group kill, but
// carries the run tag, so cancelling the run still ends it. Untagged processes live.
func TestCancelReapsDaemonsThatLeftTheProcessGroup(t *testing.T) {
	bystander := exec.Command("sleep", "60")
	if err := bystander.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { bystander.Process.Kill(); bystander.Wait() }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", `setsid sh -c 'echo $$; exec sleep 60' </dev/null 2>/dev/null & sleep 60`)
	out, _ := cmd.StdoutPipe()
	tagRun(cmd, "test-"+strconv.Itoa(time.Now().Nanosecond()))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	daemon, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatal(err)
	}
	if pg, _ := syscall.Getpgid(daemon); pg == cmd.Process.Pid {
		t.Fatalf("daemon %d stayed in the run's process group, the test proves nothing", daemon)
	}
	if !alive(daemon) {
		t.Fatal("daemon did not start")
	}

	cancel()
	cmd.Wait()

	if !waitDead(daemon) {
		t.Fatalf("daemon %d outlived the cancelled run", daemon)
	}
	if !alive(bystander.Process.Pid) {
		t.Fatal("reaping killed a process outside the run")
	}
}

func TestReapTagAfterNormalExit(t *testing.T) {
	cmd := exec.CommandContext(context.Background(), "sh", "-c", `setsid sh -c 'echo $$; exec sleep 60' </dev/null 2>/dev/null & wait`)
	out, _ := cmd.StdoutPipe()
	tag := "exit-" + strconv.Itoa(time.Now().Nanosecond())
	tagRun(cmd, tag)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, _ := bufio.NewReader(out).ReadString('\n')
	daemon, _ := strconv.Atoi(strings.TrimSpace(line))
	if daemon == 0 || !alive(daemon) {
		t.Fatal("daemon did not start")
	}
	if n := reapTag(tag); n < 1 {
		t.Fatalf("reapTag signalled %d processes, want at least 1", n)
	}
	cmd.Process.Kill()
	cmd.Wait()
	if !waitDead(daemon) {
		t.Fatalf("daemon %d survived reapTag", daemon)
	}
}

func fakeKiroScript(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "kiro")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

const (
	evToolStart = `{"type":"sessionUpdate","data":{"update":{"sessionUpdate":"tool_call","toolCallId":"t","title":"Run Command","kind":"execute","rawInput":{"command":"x"}}}}`
	evToolDone  = `{"type":"sessionUpdate","data":{"update":{"sessionUpdate":"tool_call_update","toolCallId":"t","status":"completed","title":"Run Command","content":[]}}}`
)

func withFastWatchdog(t *testing.T) {
	oldTick := idleTick
	idleTick = 50 * time.Millisecond
	t.Cleanup(func() { idleTick = oldTick })
}

// The agent finishes, but a job it started keeps the Kiro session, and so the process,
// alive. The watchdog ends the run and the leftover job with it.
func TestIdleWatchdogEndsARunHeldOpenByABackgroundJob(t *testing.T) {
	withFastWatchdog(t)
	pidFile := filepath.Join(t.TempDir(), "job.pid")
	bin := fakeKiroScript(t, "echo '"+evToolStart+"'\necho '"+evToolDone+"'\n"+
		"setsid sh -c 'echo $$ > "+pidFile+"; exec sleep 300' </dev/null >/dev/null 2>&1 &\nexec sleep 300\n")
	var events []Event
	start := time.Now()
	res := runCLI(context.Background(), bin, nil, t.TempDir(), "r0001", RunSpec{Agent: "a", Item: "BL-1"},
		300*time.Millisecond, func(e Event) { events = append(events, e) }, parseKiroStream)
	if time.Since(start) > 10*time.Second {
		t.Fatalf("run took %s, the watchdog did not end it", time.Since(start))
	}
	if !res.OK || res.Err != "" {
		t.Fatalf("an idle ending after finished work must not be a failure: %+v", res)
	}
	var said bool
	for _, e := range events {
		said = said || (e.Kind == "system" && strings.Contains(e.Text, "idle watchdog"))
	}
	if !said {
		t.Fatalf("no watchdog event emitted: %+v", events)
	}
	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	job, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	if job == 0 || !waitDead(job) {
		t.Fatalf("background job %d outlived the run", job)
	}
}

// A tool that runs longer than the idle limit is working, not stuck.
func TestIdleWatchdogLeavesALongToolAlone(t *testing.T) {
	withFastWatchdog(t)
	bin := fakeKiroScript(t, "echo '"+evToolStart+"'\nsleep 1.5\necho '"+evToolDone+"'\n"+
		`echo '{"type":"runFinished","data":{"status":"success","finalText":"ok"}}'`+"\n")
	res := runCLI(context.Background(), bin, nil, t.TempDir(), "r0002", RunSpec{Agent: "a", Item: "BL-1"},
		300*time.Millisecond, func(Event) {}, parseKiroStream)
	if !res.OK || res.Final != "ok" {
		t.Fatalf("watchdog cut a running tool call short: %+v", res)
	}
}

// The scheduler hands the limit to the runner through RunSpec, so every agent gets it.
func TestKiroRunnerUsesTheSpecIdleLimit(t *testing.T) {
	withFastWatchdog(t)
	bin := fakeKiroScript(t, "echo '"+evToolStart+"'\necho '"+evToolDone+"'\nexec sleep 300\n")
	r := &KiroRunner{Bin: bin, Root: t.TempDir()}
	start := time.Now()
	res := r.Run(context.Background(), "r0003", RunSpec{Agent: "swarm-qa", Item: "BL-1", Idle: 300 * time.Millisecond}, func(Event) {})
	if time.Since(start) > 10*time.Second || !res.OK {
		t.Fatalf("idle limit from RunSpec was not applied: %+v after %s", res, time.Since(start))
	}
}
