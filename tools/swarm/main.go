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
	d, ok := findRunnerDescriptor(runnerKind)
	if !ok {
		d = runnerRegistry[0]
	}
	agentsDir := filepath.Join(abs, d.AgentsDir)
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
	subs := newSubStore(dockerPsql(sharedPgContainer), hiveDB(), filepath.Join(hiveConfigDir(), "subscribers.json"), *noRun)
	mgr.Subs = subs
	mgr.Browser = newBrowserMCP(abs)
	if *runnerFlag != "" {
		if err := mgr.SetRunnerKind(runnerKind); err != nil {
			log.Fatalf("--runner: %v", err)
		}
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
	ec, ecErr := emailConfigFromEnv()
	if ecErr != nil {
		log.Printf("email notifications disabled: %v", ecErr)
	}
	// The email list is in the database whether or not SMTP is set up, so it can be managed before it is used.
	// In monitor-only mode it is only read.
	go subs.Run(ctx, seedFromEnv())
	if !*noRun {
		if n := reapOrphans(); n > 0 {
			log.Printf("stopped %d agent processes left over from an earlier hive that is no longer running", n)
		}
		logFigCraftStartup(mgr.GetRunnerKind())
		go mgr.RegisterAllBrowsers(ctx, log.Printf)
		go mgr.Watch(ctx)
		if ec != nil {
			log.Printf("email notifications on: via %s:%s (%s), from %s; the list is managed in the monitor", ec.Host, ec.Port, ec.Security, ec.From)
			n := newEmailNotifier(mgr, ec)
			n.Store = subs
			go n.Run(ctx)
		}
		if tg := newTelegramBotFromEnv(mgr); tg != nil {
			log.Println("telegram bot enabled")
			go tg.Run(ctx)
		}
	}
	srv := &http.Server{Addr: *addr, ReadHeaderTimeout: 10 * time.Second, Handler: (&Server{M: mgr, Subs: subs, Email: ec, Token: token, Loopback: loop, NoRun: *noRun}).Handler()}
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
