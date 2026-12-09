package main

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"io"
	"math/big"
	"mime"
	"mime/multipart"
	"net"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type sentMail struct {
	From string
	To   []string
	Data string
}

// fakeSMTP is a small SMTP server: none, starttls or tls, optional PLAIN auth, and a counter that can refuse the first connections.
type fakeSMTP struct {
	ln      net.Listener
	mode    string
	user    string
	pass    string
	tlsCert tls.Certificate
	pool    *x509.CertPool

	mu       sync.Mutex
	mails    []sentMail
	refuse   int
	authSeen string
}

func newFakeSMTP(t *testing.T, mode string) *fakeSMTP {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "127.0.0.1"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true, IsCA: true}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	f := &fakeSMTP{mode: mode, tlsCert: tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool: pool}
	f.ln, err = net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.ln.Close() })
	go f.serve()
	return f
}

func (f *fakeSMTP) serve() {
	for {
		c, err := f.ln.Accept()
		if err != nil {
			return
		}
		f.mu.Lock()
		drop := f.refuse > 0
		if drop {
			f.refuse--
		}
		f.mu.Unlock()
		if drop {
			c.Close()
			continue
		}
		go f.handle(c)
	}
}

func (f *fakeSMTP) handle(c net.Conn) {
	cfg := &tls.Config{Certificates: []tls.Certificate{f.tlsCert}}
	if f.mode == "tls" {
		c = tls.Server(c, cfg)
	}
	defer c.Close()
	r := bufio.NewReader(c)
	say := func(s string) { io.WriteString(c, s+"\r\n") }
	say("220 fake ESMTP")
	var cur sentMail
	secure := f.mode == "tls"
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		up := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(up, "EHLO"):
			io.WriteString(c, "250-fake\r\n")
			if f.mode == "starttls" && !secure {
				io.WriteString(c, "250-STARTTLS\r\n")
			}
			io.WriteString(c, "250 AUTH PLAIN\r\n")
		case up == "STARTTLS":
			say("220 go ahead")
			c = tls.Server(c, cfg)
			r = bufio.NewReader(c)
			secure = true
		case strings.HasPrefix(up, "AUTH PLAIN"):
			raw, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(line[len("AUTH PLAIN"):]))
			f.mu.Lock()
			f.authSeen = strings.ReplaceAll(string(raw), "\x00", "|")
			f.mu.Unlock()
			if string(raw) == "\x00"+f.user+"\x00"+f.pass {
				say("235 ok")
			} else {
				say("535 bad credentials")
			}
		case strings.HasPrefix(up, "MAIL FROM:"):
			cur = sentMail{From: strings.Trim(line[len("MAIL FROM:"):], "<> ")}
			say("250 ok")
		case strings.HasPrefix(up, "RCPT TO:"):
			cur.To = append(cur.To, strings.Trim(line[len("RCPT TO:"):], "<> "))
			say("250 ok")
		case up == "DATA":
			say("354 go")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				b.WriteString(strings.TrimPrefix(l, "."))
			}
			cur.Data = b.String()
			f.mu.Lock()
			f.mails = append(f.mails, cur)
			f.mu.Unlock()
			say("250 queued")
		case up == "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

func (f *fakeSMTP) got() []sentMail {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sentMail{}, f.mails...)
}

func (f *fakeSMTP) waitFor(t *testing.T, n int) []sentMail {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if m := f.got(); len(m) >= n {
			return m
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected %d mails, got %d", n, len(f.got()))
	return nil
}

func (f *fakeSMTP) config(security string) *EmailConfig {
	host, port, _ := net.SplitHostPort(f.ln.Addr().String())
	c := &EmailConfig{Host: host, Port: port, From: "Hive <hive@example.com>", To: []string{"me@example.com"}, Security: security, BaseURL: "https://hive.example.com", rootCAs: f.pool}
	if err := c.normalize(); err != nil {
		panic(err)
	}
	c.backoff = []time.Duration{10 * time.Millisecond, 10 * time.Millisecond}
	return c
}

// parts returns the decoded text and html bodies and the headers of a sent message.
func parts(t *testing.T, raw string) (hdr mail.Header, text, html string) {
	t.Helper()
	m, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	mt, params, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil || mt != "multipart/alternative" {
		t.Fatalf("content type %q %v", mt, err)
	}
	mr := multipart.NewReader(m.Body, params["boundary"])
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(p) // multipart decodes quoted-printable itself
		switch {
		case strings.HasPrefix(p.Header.Get("Content-Type"), "text/plain"):
			text = string(b)
		case strings.HasPrefix(p.Header.Get("Content-Type"), "text/html"):
			html = string(b)
		}
	}
	return m.Header, text, html
}

func subjectOf(t *testing.T, h mail.Header) string {
	t.Helper()
	s, err := new(mime.WordDecoder).DecodeHeader(h.Get("Subject"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// escalatedRepo is a project folder holding one escalated item.
func escalatedRepo(t *testing.T) (string, Event) {
	t.Helper()
	root := repo(t)
	tpl := mustRead(t, filepath.Join(root, "docs", "backlog", "_template.md"))
	tpl = setFrontMatter(tpl, "id", "BL-001")
	tpl = setFrontMatter(tpl, "title", "Login form")
	tpl = setFrontMatter(tpl, "stage", "build")
	tpl = setFrontMatter(tpl, "owner", "swarm-backend")
	tpl = setFrontMatter(tpl, "status", "escalated")
	tpl, _ = appendRow(tpl, "Handoff log", "2026-01-01", "swarm-po", "swarm-backend", "Contract merged", "build it")
	if err := os.WriteFile(filepath.Join(root, "docs", "backlog", "BL-001-login.md"), []byte(tpl), 0o644); err != nil {
		t.Fatal(err)
	}
	return root, Event{Item: "BL-001", Kind: "escalation", Text: "E2: needs the production API key. Recommended: <script>alert(1)</script> add it to .env.prod", TS: time.Now()}
}

func TestEmailDeliveryOverEveryTransport(t *testing.T) {
	root, ev := escalatedRepo(t)
	for _, mode := range []string{"none", "starttls", "tls"} {
		t.Run(mode, func(t *testing.T) {
			f := newFakeSMTP(t, mode)
			f.user, f.pass = "hive", "s3cret"
			c := f.config(mode)
			c.User, c.Pass = "hive", "s3cret"
			d, ok := c.emailDataFor("demo-app", root, ev)
			if !ok {
				t.Fatal("escalation produced no email")
			}
			if err := c.Deliver(context.Background(), d); err != nil {
				t.Fatal(err)
			}
			m := f.waitFor(t, 1)[0]
			if m.From != "hive@example.com" || len(m.To) != 1 || m.To[0] != "me@example.com" {
				t.Fatalf("envelope %+v", m)
			}
			if f.authSeen != "|hive|s3cret" {
				t.Fatalf("auth %q", f.authSeen)
			}
			h, text, html := parts(t, m.Data)
			if got := subjectOf(t, h); got != "[Hive] demo-app: BL-001 needs you (E2)" {
				t.Fatalf("subject %q", got)
			}
			for _, want := range []string{"BL-001", "Login form", "needs the production API key", "https://hive.example.com/?project=demo-app", "/reply BL-001", "Contract merged"} {
				if !strings.Contains(text, want) {
					t.Errorf("text part lacks %q:\n%s", want, text)
				}
				if !strings.Contains(html, want) {
					t.Errorf("html part lacks %q", want)
				}
			}
			if strings.Contains(html, "<script>") || !strings.Contains(html, "&lt;script&gt;") {
				t.Errorf("agent text is not escaped in the html part:\n%s", html)
			}
			if h.Get("Message-Id") == "" || h.Get("Date") == "" || h.Get("Auto-Submitted") == "" {
				t.Errorf("headers %v", h)
			}
		})
	}
}

func TestEmailAuthFailureIsReported(t *testing.T) {
	root, ev := escalatedRepo(t)
	f := newFakeSMTP(t, "none")
	f.user, f.pass = "hive", "right"
	c := f.config("none")
	c.User, c.Pass = "hive", "wrong"
	d, _ := c.emailDataFor("demo", root, ev)
	c.backoff = nil
	if err := c.Deliver(context.Background(), d); err == nil || !strings.Contains(err.Error(), "auth") {
		t.Fatalf("err %v", err)
	}
	if len(f.got()) != 0 {
		t.Fatal("a mail went out without auth")
	}
}

func TestEmailStartTLSIsRequiredNotOptional(t *testing.T) {
	f := newFakeSMTP(t, "none") // offers no STARTTLS
	c := f.config("starttls")
	err := c.Deliver(context.Background(), EmailData{Kind: "escalation", Project: "demo", Summary: "x"})
	if err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("a plaintext fallback was allowed: %v", err)
	}
	if len(f.got()) != 0 {
		t.Fatal("mail sent in plaintext")
	}
}

func TestEmailTemplatesAndHeaders(t *testing.T) {
	cfg := &EmailConfig{Host: "h", From: "a@b.co", To: []string{"c@d.co"}}
	if err := cfg.normalize(); err != nil {
		t.Fatal(err)
	}
	// a project name with a line break cannot add a header
	d := EmailData{Kind: "escalation", Project: "x\r\nBcc: evil@example.com", Item: "BL-1", Code: "E1", Summary: "s", Reason: "E1: s"}
	subject, text, html, err := cfg.render("escalation", d)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := cfg.buildMessage(subject, text, html)
	if err != nil {
		t.Fatal(err)
	}
	m, err := mail.ReadMessage(strings.NewReader(string(msg)))
	if err != nil {
		t.Fatal(err)
	}
	if m.Header.Get("Bcc") != "" || strings.Contains(subject, "\n") {
		t.Fatalf("header injection: %q %v", subject, m.Header)
	}
	// non-ASCII survives
	subject2, _, _, _ := cfg.render("escalation", EmailData{Kind: "escalation", Project: "café", Item: "BL-2"})
	msg2, _ := cfg.buildMessage(subject2, "t", "<p>t</p>")
	m2, _ := mail.ReadMessage(strings.NewReader(string(msg2)))
	if got := subjectOf(t, m2.Header); !strings.Contains(got, "café") {
		t.Fatalf("subject %q", got)
	}
	// a file in the templates folder replaces the built-in one
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "escalation.subject.tmpl"), []byte("custom {{.Project}}"), 0o644)
	cfg.TmplDir = dir
	s3, txt3, _, err := cfg.render("escalation", EmailData{Project: "p"})
	if err != nil || s3 != "custom p" || !strings.Contains(txt3, "needs your decision") {
		t.Fatalf("override: %q %q %v", s3, txt3, err)
	}
	// a broken override is an error, not a silent fallback
	os.WriteFile(filepath.Join(dir, "escalation.txt.tmpl"), []byte("{{.Nope"), 0o644)
	if _, _, _, err := cfg.render("escalation", EmailData{}); err == nil {
		t.Fatal("broken template accepted")
	}
}

func TestEmailConfigFromEnv(t *testing.T) {
	clear := func() {
		for _, k := range []string{"SWARM_SMTP_HOST", "SWARM_SMTP_PORT", "SWARM_SMTP_USER", "SWARM_SMTP_PASS", "SWARM_SMTP_FROM", "SWARM_SMTP_SECURITY", "SWARM_EMAIL_TO", "SWARM_PUBLIC_URL", "SWARM_EMAIL_TEMPLATES_DIR"} {
			t.Setenv(k, "")
		}
	}
	clear()
	if c, err := emailConfigFromEnv(); c != nil || err != nil {
		t.Fatalf("unset: %v %v", c, err)
	}
	t.Setenv("SWARM_SMTP_HOST", "smtp.example.com")
	if _, err := emailConfigFromEnv(); err == nil {
		t.Fatal("a half configuration was accepted")
	}
	t.Setenv("SWARM_SMTP_FROM", "Hive <hive@example.com>")
	t.Setenv("SWARM_EMAIL_TO", "me@example.com, you@example.com ,")
	t.Setenv("SWARM_PUBLIC_URL", "https://hive.example.com/")
	c, err := emailConfigFromEnv()
	if err != nil || c.Port != "587" || c.Security != "starttls" || len(c.To) != 2 || c.BaseURL != "https://hive.example.com" {
		t.Fatalf("defaults %+v %v", c, err)
	}
	t.Setenv("SWARM_SMTP_PORT", "465")
	if c, _ := emailConfigFromEnv(); c.Security != "tls" {
		t.Fatalf("465 should default to tls: %s", c.Security)
	}
	t.Setenv("SWARM_SMTP_SECURITY", "ssl")
	if _, err := emailConfigFromEnv(); err == nil {
		t.Fatal("unknown security accepted")
	}
	t.Setenv("SWARM_SMTP_SECURITY", "")
	t.Setenv("SWARM_EMAIL_TO", "not-an-address")
	if _, err := emailConfigFromEnv(); err == nil {
		t.Fatal("bad recipient accepted")
	}
	t.Setenv("SWARM_EMAIL_TO", "me@example.com\r\nBcc: x@y.z")
	if _, err := emailConfigFromEnv(); err == nil {
		t.Fatal("line break in an address accepted")
	}
}

func TestEmailOnlyForEventsThatNeedTheUser(t *testing.T) {
	c := &EmailConfig{}
	for _, ev := range []Event{
		{Kind: "run_end", Status: "failed"}, {Kind: "message", Text: "E2: hi"}, {Kind: "handoff"},
		{Kind: "system", Text: "paused: setting up the project"}, {Kind: "system", Text: "resumed"},
	} {
		if _, ok := c.emailDataFor("p", "", ev); ok {
			t.Errorf("%+v produced an email", ev)
		}
	}
	d, ok := c.emailDataFor("p", "", Event{Kind: "system", Text: "paused: E6: credit budget 5.0 reached (5.2 used)"})
	if !ok || d.Kind != "paused" || d.Code != "E6" || !strings.HasPrefix(d.Summary, "credit budget") {
		t.Fatalf("pause %+v %v", d, ok)
	}
	if g, ok := c.emailDataFor("p", "", Event{Kind: "escalation", From: "docs/backlog/goals/GOAL-1.md", Text: "E5: goal GOAL-1.md could not be planned"}); !ok || g.Item != "" || g.Code != "E5" {
		t.Fatalf("goal escalation %+v", g)
	}
}

func TestNotifierSendsOncePerEscalationAndRetries(t *testing.T) {
	root, _ := escalatedRepo(t)
	f := newFakeSMTP(t, "none")
	f.refuse = 1 // the first connection is dropped
	c := f.config("none")
	s := startSched(t, root, defaultConfig(), "happy")
	n := newEmailNotifier(managerFor(root, s), c)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	n.sync(ctx)
	time.Sleep(50 * time.Millisecond)

	items, _ := loadItems(root)
	s.escalate(items[0], "E2: needs the production API key")
	s.Hub.Emit(Event{Item: "BL-001", Kind: "escalation", Text: "E2: needs the production API key"}) // same again
	m := f.waitFor(t, 1)
	time.Sleep(200 * time.Millisecond)
	if got := f.got(); len(got) != 1 {
		t.Fatalf("expected one mail after a retry and a duplicate, got %d", len(got))
	}
	_, text, _ := parts(t, m[0].Data)
	if !strings.Contains(text, "BL-001") {
		t.Fatalf("text %s", text)
	}

	s.Hub.Emit(Event{Item: "BL-001", Kind: "escalation", Text: "E3: a different decision"})
	f.waitFor(t, 2)
	s.Pause("E6: credit budget 5.0 reached (5.2 used)")
	got := f.waitFor(t, 3)
	h, _, _ := parts(t, got[2].Data)
	if !strings.Contains(subjectOf(t, h), "is paused (E6)") {
		t.Fatalf("pause subject %q", subjectOf(t, h))
	}
}

func TestSendTestMail(t *testing.T) {
	f := newFakeSMTP(t, "none")
	c := f.config("none")
	if err := c.SendTest(context.Background()); err != nil {
		t.Fatal(err)
	}
	h, text, _ := parts(t, f.waitFor(t, 1)[0].Data)
	if !strings.Contains(subjectOf(t, h), "needs you") || !strings.Contains(text, "test from Sabit Hive") {
		t.Fatalf("%q %q", subjectOf(t, h), text)
	}
}
