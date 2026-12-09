// Command swarm runs the agent team's scheduler and serves the monitoring UI.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func main() {
	root := flag.String("root", ".", "repository root")
	addr := flag.String("addr", "127.0.0.1:7777", "listen address")
	noRun := flag.Bool("no-run", false, "monitor only: serve the UI, start no agents")
	emailTest := flag.Bool("email-test", false, "send a test notification email with the SWARM_SMTP_* settings and exit")
	runnerFlag := flag.String("runner", "", "agent CLI runner: auto, agy, or kiro (default SWARM_RUNNER or auto)")
	flag.Parse()

	abs, err := filepath.Abs(*root)
	if err != nil {
		log.Fatal(err)
	}
	if *emailTest {
		runEmailTest()
		return
	}
	runnerKind := resolveRunnerKind(abs, *runnerFlag)
	agentsDir := filepath.Join(abs, ".agents", "agents")
	if runnerKind == "kiro" {
		agentsDir = filepath.Join(abs, ".kiro", "agents")
	}
	if _, err := os.Stat(agentsDir); err != nil {
		log.Fatalf("%s has no %s: pass --root <repo>", abs, agentsDir)
	}
	hiveDir = abs
	cfg, err := loadConfig(abs)
	if err != nil {
		log.Fatalf("swarm.config.json: %v", err)
	}
	host, _, err := net.SplitHostPort(*addr)
	if err != nil {
		log.Fatalf("--addr: %v", err)
	}
	loop := isLoopbackHost(host)
	token := os.Getenv("SWARM_TOKEN")
	if !loop && token == "" {
		log.Fatal("refusing to listen on a non-loopback address without SWARM_TOKEN set")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	mgr := newManager(ctx, abs, cfg, *noRun)
	if *runnerFlag != "" {
		mgr.SetRunnerKind(runnerKind)
	}
	if err := mgr.Load(); err != nil {
		log.Fatalf("projects: %v", err)
	}
	if !*noRun {
		if err := os.MkdirAll(mgr.Dir, 0o755); err != nil {
			log.Printf("cannot create the projects directory %s: %v", mgr.Dir, err)
		}
	} else if _, err := os.Stat(mgr.Dir); err != nil {
		log.Printf("projects directory %s does not exist", mgr.Dir)
	}
	if !*noRun {
		logFigCraftStartup(mgr.RunnerKind)
		go mgr.Watch(ctx)
		if ec, err := emailConfigFromEnv(); err != nil {
			log.Printf("email notifications disabled: %v", err)
		} else if ec != nil {
			log.Printf("email notifications on: %s via %s:%s (%s)", strings.Join(ec.To, ", "), ec.Host, ec.Port, ec.Security)
			go newEmailNotifier(mgr, ec).Run(ctx)
		}
		if tg := newTelegramBotFromEnv(mgr); tg != nil {
			log.Println("telegram bot enabled")
			go tg.Run(ctx)
		}
	}
	srv := &http.Server{Addr: *addr, ReadHeaderTimeout: 10 * time.Second, Handler: (&Server{M: mgr, Token: token, Loopback: loop, NoRun: *noRun}).Handler()}
	go func() {
		<-ctx.Done()
		srv.Shutdown(context.Background())
	}()
	mode := "running agents (" + mgr.RunnerKind + ")"
	if *noRun {
		mode = "monitor only"
	}
	fmt.Printf("Sabit Hive: http://%s  (%s, %d projects in %s)\n", *addr, mode, len(mgr.list()), mgr.Dir)
	if err := srv.ListenAndServe(); err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
