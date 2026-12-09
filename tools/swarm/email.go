package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"embed"
	"encoding/hex"
	"fmt"
	htmltemplate "html/template"
	"log"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/smtp"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	texttemplate "text/template"
	"time"
)

// Email notifications: when a project needs the user (an escalation, or a pause with an E-code) the hive sends one
// email. Settings come from the environment (names in .env.example). Templates are in emailtmpl/ and can be
// replaced file by file from SWARM_EMAIL_TEMPLATES_DIR.

//go:embed emailtmpl/*.tmpl
var emailTemplates embed.FS

type EmailConfig struct {
	Host     string
	Port     string
	User     string
	Pass     string
	From     string
	To       []string
	Security string // starttls | tls | none
	BaseURL  string // public URL of the monitor, for the link in the mail
	TmplDir  string // optional folder of replacement templates

	// Test hooks.
	rootCAs  *x509.CertPool
	backoff  []time.Duration
	dedupFor time.Duration
}

// emailConfigFromEnv returns nil when email is not configured. Host, From and at least one recipient are required.
func emailConfigFromEnv() (*EmailConfig, error) {
	c := &EmailConfig{
		Host:     strings.TrimSpace(os.Getenv("SWARM_SMTP_HOST")),
		Port:     strings.TrimSpace(os.Getenv("SWARM_SMTP_PORT")),
		User:     os.Getenv("SWARM_SMTP_USER"),
		Pass:     os.Getenv("SWARM_SMTP_PASS"),
		From:     strings.TrimSpace(os.Getenv("SWARM_SMTP_FROM")),
		Security: strings.ToLower(strings.TrimSpace(os.Getenv("SWARM_SMTP_SECURITY"))),
		BaseURL:  strings.TrimRight(strings.TrimSpace(os.Getenv("SWARM_PUBLIC_URL")), "/"),
		TmplDir:  strings.TrimSpace(os.Getenv("SWARM_EMAIL_TEMPLATES_DIR")),
	}
	for _, a := range strings.Split(os.Getenv("SWARM_EMAIL_TO"), ",") {
		if a = strings.TrimSpace(a); a != "" {
			c.To = append(c.To, a)
		}
	}
	if c.Host == "" && c.From == "" && len(c.To) == 0 {
		return nil, nil
	}
	if err := c.normalize(); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *EmailConfig) normalize() error {
	if c.Host == "" || c.From == "" || len(c.To) == 0 {
		return fmt.Errorf("email needs SWARM_SMTP_HOST, SWARM_SMTP_FROM and SWARM_EMAIL_TO")
	}
	if c.Port == "" {
		c.Port = "587"
		if c.Security == "tls" {
			c.Port = "465"
		}
	}
	if c.Security == "" {
		switch c.Port {
		case "465":
			c.Security = "tls"
		case "25":
			c.Security = "none"
		default:
			c.Security = "starttls"
		}
	}
	if c.Security != "starttls" && c.Security != "tls" && c.Security != "none" {
		return fmt.Errorf("SWARM_SMTP_SECURITY must be starttls, tls or none")
	}
	if _, err := mailAddress(c.From); err != nil {
		return fmt.Errorf("SWARM_SMTP_FROM: %v", err)
	}
	for _, t := range c.To {
		if _, err := mailAddress(t); err != nil {
			return fmt.Errorf("SWARM_EMAIL_TO: %v", err)
		}
	}
	if c.backoff == nil {
		c.backoff = []time.Duration{2 * time.Second, 15 * time.Second}
	}
	if c.dedupFor == 0 {
		c.dedupFor = 15 * time.Minute
	}
	return nil
}

var addrOnly = regexp.MustCompile(`^[^\s<>@,;"]+@[^\s<>@,;"]+$`)

// mailAddress extracts the bare address from "Name <a@b>" or "a@b" and refuses anything that could carry a header.
func mailAddress(s string) (string, error) {
	s = strings.TrimSpace(s)
	if strings.ContainsAny(s, "\r\n") {
		return "", fmt.Errorf("address contains a line break")
	}
	if i := strings.LastIndex(s, "<"); i >= 0 && strings.HasSuffix(s, ">") {
		s = s[i+1 : len(s)-1]
	}
	if !addrOnly.MatchString(s) {
		return "", fmt.Errorf("%q is not an email address", s)
	}
	return s, nil
}

// EmailData is what the templates see. Every string is untrusted text from an agent; the HTML template escapes it.
type EmailData struct {
	Subject     string
	Kind        string // escalation | paused
	Project     string
	Item        string
	Title       string
	Stage       string
	Pipeline    string // the item kind: spec, patch, video, ...
	Owner       string
	Code        string // E1..E8 when the reason starts with one
	Summary     string // the reason without the code
	Reason      string // the reason as written
	LastHandoff string
	Link        string
	Time        string
}

var reasonCode = regexp.MustCompile(`^(E\d+)\s*[:.-]?\s*`)

// emailDataFor builds the template data for a hub event, or returns false when the event needs no email.
func (c *EmailConfig) emailDataFor(project, root string, ev Event) (EmailData, bool) {
	d := EmailData{Project: project, Time: ev.TS.Format("2006-01-02 15:04 MST")}
	if ev.TS.IsZero() {
		d.Time = time.Now().Format("2006-01-02 15:04 MST")
	}
	switch {
	case ev.Kind == "escalation":
		d.Kind, d.Reason, d.Item = "escalation", strings.TrimSpace(ev.Text), ev.Item
	case ev.Kind == "system" && strings.HasPrefix(ev.Text, "paused: E"):
		d.Kind, d.Reason = "paused", strings.TrimSpace(strings.TrimPrefix(ev.Text, "paused: "))
	default:
		return d, false
	}
	d.Summary = d.Reason
	if m := reasonCode.FindStringSubmatch(d.Reason); m != nil {
		d.Code, d.Summary = m[1], strings.TrimSpace(d.Reason[len(m[0]):])
	}
	if d.Item != "" && root != "" {
		if items, err := loadItems(root); err == nil {
			for _, it := range items {
				if it.ID == d.Item {
					d.Title, d.Stage, d.Owner, d.Pipeline = it.Title, it.Stage, it.Owner, it.Kind
					if n := len(it.Handoffs); n > 0 {
						d.LastHandoff = clip(strings.Join(it.Handoffs[n-1], " | "), 400)
					}
				}
			}
		}
	}
	if c.BaseURL != "" {
		d.Link = c.BaseURL + "/?project=" + url.QueryEscape(project)
	}
	return d, true
}

// render fills one template pair. A file in TmplDir wins over the built-in one.
func (c *EmailConfig) render(kind string, d EmailData) (subject, text, html string, err error) {
	read := func(name string) (string, error) {
		if c.TmplDir != "" {
			if b, err := os.ReadFile(filepath.Join(c.TmplDir, filepath.Base(name))); err == nil {
				return string(b), nil
			}
		}
		b, err := emailTemplates.ReadFile("emailtmpl/" + name)
		return string(b), err
	}
	run := func(name string, isHTML bool, data EmailData) (string, error) {
		src, err := read(name)
		if err != nil {
			return "", err
		}
		var buf bytes.Buffer
		if isHTML {
			t, err := htmltemplate.New(name).Parse(src)
			if err != nil {
				return "", fmt.Errorf("%s: %w", name, err)
			}
			err = t.Execute(&buf, data)
			return buf.String(), err
		}
		t, err := texttemplate.New(name).Parse(src)
		if err != nil {
			return "", fmt.Errorf("%s: %w", name, err)
		}
		err = t.Execute(&buf, data)
		return buf.String(), err
	}
	if subject, err = run(kind+".subject.tmpl", false, d); err != nil {
		return
	}
	subject = strings.Join(strings.Fields(subject), " ")
	d.Subject = subject
	if text, err = run(kind+".txt.tmpl", false, d); err != nil {
		return
	}
	html, err = run(kind+".html.tmpl", true, d)
	return
}

func headerSafe(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ").Replace(s)
}

// buildMessage makes a multipart/alternative message: plain text first, then HTML.
func (c *EmailConfig) buildMessage(subject, text, html string) ([]byte, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part := func(ctype, content string) error {
		h := textproto.MIMEHeader{}
		h.Set("Content-Type", ctype+"; charset=utf-8")
		h.Set("Content-Transfer-Encoding", "quoted-printable")
		pw, err := mw.CreatePart(h)
		if err != nil {
			return err
		}
		qp := quotedprintable.NewWriter(pw)
		if _, err := qp.Write([]byte(content)); err != nil {
			return err
		}
		return qp.Close()
	}
	if err := part("text/plain", text); err != nil {
		return nil, err
	}
	if err := part("text/html", html); err != nil {
		return nil, err
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}
	id := make([]byte, 12)
	rand.Read(id)
	fromAddr, _ := mailAddress(c.From)
	domain := "localhost"
	if i := strings.LastIndex(fromAddr, "@"); i >= 0 {
		domain = fromAddr[i+1:]
	}
	var msg bytes.Buffer
	hdr := func(k, v string) { fmt.Fprintf(&msg, "%s: %s\r\n", k, headerSafe(v)) }
	hdr("From", c.From)
	hdr("To", strings.Join(c.To, ", "))
	hdr("Subject", mime.QEncoding.Encode("utf-8", subject))
	hdr("Date", time.Now().Format(time.RFC1123Z))
	hdr("Message-ID", "<"+hex.EncodeToString(id)+"@"+domain+">")
	hdr("MIME-Version", "1.0")
	hdr("Auto-Submitted", "auto-generated")
	hdr("Content-Type", "multipart/alternative; boundary="+mw.Boundary())
	msg.WriteString("\r\n")
	msg.Write(body.Bytes())
	return msg.Bytes(), nil
}

// send delivers one message to every recipient.
func (c *EmailConfig) send(ctx context.Context, msg []byte) error {
	addr := net.JoinHostPort(c.Host, c.Port)
	d := net.Dialer{Timeout: 15 * time.Second}
	tlsCfg := &tls.Config{ServerName: c.Host, RootCAs: c.rootCAs, MinVersion: tls.VersionTLS12}
	var conn net.Conn
	var err error
	if c.Security == "tls" {
		conn, err = (&tls.Dialer{NetDialer: &d, Config: tlsCfg}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("connect %s: %w", addr, err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(60 * time.Second))
	cl, err := smtp.NewClient(conn, c.Host)
	if err != nil {
		return fmt.Errorf("smtp greeting: %w", err)
	}
	defer cl.Close()
	if c.Security == "starttls" {
		if ok, _ := cl.Extension("STARTTLS"); !ok {
			return fmt.Errorf("the server does not offer STARTTLS; set SWARM_SMTP_SECURITY=none only on a trusted network")
		}
		if err := cl.StartTLS(tlsCfg); err != nil {
			return fmt.Errorf("starttls: %w", err)
		}
	}
	if c.User != "" {
		if err := cl.Auth(smtp.PlainAuth("", c.User, c.Pass, c.Host)); err != nil {
			return fmt.Errorf("auth: %w", err)
		}
	}
	from, _ := mailAddress(c.From)
	if err := cl.Mail(from); err != nil {
		return fmt.Errorf("MAIL FROM: %w", err)
	}
	for _, t := range c.To {
		a, _ := mailAddress(t)
		if err := cl.Rcpt(a); err != nil {
			return fmt.Errorf("RCPT %s: %w", a, err)
		}
	}
	w, err := cl.Data()
	if err != nil {
		return fmt.Errorf("DATA: %w", err)
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("message refused: %w", err)
	}
	return cl.Quit()
}

// Deliver renders and sends one notification, retrying with the configured backoff.
func (c *EmailConfig) Deliver(ctx context.Context, d EmailData) error {
	subject, text, html, err := c.render(d.Kind, d)
	if err != nil {
		return err
	}
	msg, err := c.buildMessage(subject, text, html)
	if err != nil {
		return err
	}
	for i := 0; ; i++ {
		if err = c.send(ctx, msg); err == nil || i >= len(c.backoff) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(c.backoff[i]):
		}
	}
}

// SendTest sends a sample escalation, to check the settings.
func (c *EmailConfig) SendTest(ctx context.Context) error {
	return c.Deliver(ctx, EmailData{Kind: "escalation", Project: "demo", Item: "BL-000", Title: "Test notification", Stage: "build", Owner: "swarm-po",
		Code: "E2", Summary: "This is a test from Sabit Hive. If you can read it, email notifications work.", Reason: "E2: test",
		Link: firstNonEmpty(c.BaseURL, ""), Time: time.Now().Format("2006-01-02 15:04 MST")})
}

// EmailNotifier sends an email for each escalation and E-coded pause of every project.
type EmailNotifier struct {
	C *EmailConfig
	M *Manager

	mu      sync.Mutex
	watched map[string]bool
	sent    map[string]time.Time
}

func newEmailNotifier(m *Manager, c *EmailConfig) *EmailNotifier {
	return &EmailNotifier{C: c, M: m, watched: map[string]bool{}, sent: map[string]time.Time{}}
}

func (n *EmailNotifier) Run(ctx context.Context) {
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	for {
		n.sync(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (n *EmailNotifier) sync(ctx context.Context) {
	for _, p := range n.M.list() {
		n.mu.Lock()
		seen := n.watched[p.Name]
		n.watched[p.Name] = true
		n.mu.Unlock()
		if !seen {
			go n.watch(ctx, p)
		}
	}
}

func (n *EmailNotifier) watch(ctx context.Context, p *Project) {
	ch, unsub := p.S.Hub.Subscribe()
	defer unsub()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			n.handle(ctx, p.Name, p.Root, ev)
		}
	}
}

// handle sends the email for one event. The same project, item and reason is sent once per dedup window.
func (n *EmailNotifier) handle(ctx context.Context, project, root string, ev Event) {
	d, ok := n.C.emailDataFor(project, root, ev)
	if !ok {
		return
	}
	key := project + "|" + d.Kind + "|" + d.Item + "|" + d.Reason
	n.mu.Lock()
	now := time.Now()
	for k, at := range n.sent {
		if now.Sub(at) > n.C.dedupFor {
			delete(n.sent, k)
		}
	}
	if _, dup := n.sent[key]; dup {
		n.mu.Unlock()
		return
	}
	n.sent[key] = now
	n.mu.Unlock()
	go func() {
		if err := n.C.Deliver(ctx, d); err != nil && ctx.Err() == nil {
			log.Printf("email: not sent for %s %s: %v", project, firstNonEmpty(d.Item, d.Kind), err)
			n.mu.Lock()
			delete(n.sent, key) // let a later identical event try again
			n.mu.Unlock()
		}
	}()
}

// runEmailTest is the --email-test flag: send one sample mail and report the result.
func runEmailTest() {
	c, err := emailConfigFromEnv()
	if err != nil {
		log.Fatalf("email settings: %v", err)
	}
	if c == nil {
		log.Fatal("email is not configured: set SWARM_SMTP_HOST, SWARM_SMTP_FROM and SWARM_EMAIL_TO")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c.backoff = nil
	if err := c.SendTest(ctx); err != nil {
		log.Fatalf("test email failed: %v", err)
	}
	fmt.Printf("test email sent to %s via %s:%s (%s)\n", strings.Join(c.To, ", "), c.Host, c.Port, c.Security)
}
