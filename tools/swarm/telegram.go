package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const defaultTelegramAPI = "https://api.telegram.org"

type topicTarget struct {
	ChatID   int64
	ThreadID int64
}

// TelegramBot bridges Sabit Hive projects with Telegram chats and forum topics
// via long-polling (prompting/commands) and Hub subscriptions (event reporting).
type TelegramBot struct {
	Token   string
	Allowed map[int64]bool
	M       *Manager
	BaseURL string
	Client  *http.Client

	mu            sync.Mutex
	selected      map[topicTarget]string // (chatID, threadID) -> active project
	projectTopics map[string]topicTarget // project -> bound topic
	reportTopics  map[string]topicTarget // "<project|*>:<reports|escalations>" -> topic
	watched       map[string]bool        // project -> event watcher started
}

// newTelegramBotFromEnv creates a TelegramBot when TELEGRAM_BOT_TOKEN is set.
// Returns nil when disabled.
func newTelegramBotFromEnv(m *Manager) *TelegramBot {
	token := strings.TrimSpace(os.Getenv("TELEGRAM_BOT_TOKEN"))
	if token == "" {
		return nil
	}
	allowed := parseAllowedChats(os.Getenv("TELEGRAM_ALLOWED_CHAT_IDS"))
	if len(allowed) == 0 {
		log.Println("telegram: TELEGRAM_BOT_TOKEN is set without TELEGRAM_ALLOWED_CHAT_IDS; bot disabled for safety")
		return nil
	}
	return &TelegramBot{
		Token:         token,
		Allowed:       allowed,
		M:             m,
		BaseURL:       defaultTelegramAPI,
		Client:        &http.Client{Timeout: 45 * time.Second},
		selected:      map[topicTarget]string{},
		projectTopics: map[string]topicTarget{},
		reportTopics:  map[string]topicTarget{},
		watched:       map[string]bool{},
	}
}

func parseAllowedChats(raw string) map[int64]bool {
	out := map[int64]bool{}
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if id, err := strconv.ParseInt(part, 10, 64); err == nil {
			out[id] = true
		}
	}
	return out
}

// Run starts the project event watchers and the Telegram long-polling loop.
func (b *TelegramBot) Run(ctx context.Context) {
	go b.watchProjectsLoop(ctx)

	offset := int64(0)
	for {
		if ctx.Err() != nil {
			return
		}
		updates, err := b.getUpdates(ctx, offset, 30)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Printf("telegram getUpdates: %v", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(3 * time.Second):
			}
			continue
		}
		for _, u := range updates {
			if u.UpdateID >= offset {
				offset = u.UpdateID + 1
			}
			if u.Message != nil && u.Message.Text != "" {
				b.handleMessage(ctx, u.Message)
			}
		}
	}
}

func (b *TelegramBot) watchProjectsLoop(ctx context.Context) {
	b.syncWatchers(ctx)
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			b.syncWatchers(ctx)
		}
	}
}

func (b *TelegramBot) syncWatchers(ctx context.Context) {
	for _, p := range b.M.list() {
		b.mu.Lock()
		seen := b.watched[p.Name]
		if !seen {
			b.watched[p.Name] = true
		}
		b.mu.Unlock()
		if !seen {
			go b.watchProject(ctx, p)
		}
	}
}

func (b *TelegramBot) watchProject(ctx context.Context, p *Project) {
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
			if msg := formatTelegramEvent(p.Name, ev); msg != "" {
				for _, dst := range b.targetsForEvent(p.Name, ev) {
					if err := b.sendMessage(ctx, dst.ChatID, dst.ThreadID, msg); err != nil && ctx.Err() == nil {
						log.Printf("telegram sendMessage(%d/%d): %v", dst.ChatID, dst.ThreadID, err)
					}
				}
			}
		}
	}
}

func (b *TelegramBot) targetsForEvent(project string, ev Event) []topicTarget {
	kind := "reports"
	if ev.Kind == "escalation" {
		kind = "escalations"
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if dst, ok := b.reportTopics[project+":"+kind]; ok {
		return []topicTarget{dst}
	}
	if dst, ok := b.reportTopics["*:"+kind]; ok {
		return []topicTarget{dst}
	}
	if dst, ok := b.projectTopics[project]; ok {
		return []topicTarget{dst}
	}
	out := make([]topicTarget, 0, len(b.Allowed))
	for chatID := range b.Allowed {
		out = append(out, topicTarget{ChatID: chatID})
	}
	return out
}

// formatTelegramEvent converts important Hub events into concise Telegram reports.
func formatTelegramEvent(project string, ev Event) string {
	switch ev.Kind {
	case "escalation":
		item := firstNonEmpty(ev.Item, "goal")
		return fmt.Sprintf("🚨 [%s] Eskalasi pada %s\n%s\n\nBalas dengan:\n/reply %s <jawaban>", project, item, ev.Text, item)
	case "run_end":
		icon := "✅"
		if ev.Status != "ok" {
			icon = "❌"
		}
		target := firstNonEmpty(ev.Item, "goal")
		line := fmt.Sprintf("%s [%s] %s (%s) selesai: %s", icon, project, ev.Agent, target, ev.Status)
		if ev.Credits > 0 {
			line += fmt.Sprintf(" (%.2f k-tok)", ev.Credits)
		}
		if ev.Text != "" {
			line += "\n" + clip(ev.Text, 400)
		}
		return line
	case "handoff":
		return fmt.Sprintf("➡️ [%s] %s: %s → %s\n%s", project, ev.Item, ev.From, ev.To, clip(ev.Text, 300))
	case "system":
		if strings.HasPrefix(ev.Text, "paused:") || strings.Contains(ev.Text, "created") || strings.Contains(ev.Text, "failed") {
			return fmt.Sprintf("ℹ️ [%s] %s", project, ev.Text)
		}
	}
	return ""
}

func (b *TelegramBot) activeProject(target topicTarget) (*Project, error) {
	b.mu.Lock()
	name := b.selected[target]
	b.mu.Unlock()
	if name != "" {
		if p := b.M.Get(name); p != nil {
			return p, nil
		}
	}
	ps := b.M.list()
	if len(ps) == 1 {
		b.mu.Lock()
		b.selected[target] = ps[0].Name
		b.mu.Unlock()
		return ps[0], nil
	}
	if len(ps) == 0 {
		return nil, fmt.Errorf("belum ada project. Buat dengan /newproject <nama>")
	}
	return nil, fmt.Errorf("pilih project untuk topic ini dengan /use <nama> (lihat /projects)")
}

func (b *TelegramBot) handleMessage(ctx context.Context, m *tgMessage) {
	chatID := m.Chat.ID
	if !b.Allowed[chatID] {
		log.Printf("telegram: ignored message from unauthorized chat %d", chatID)
		return
	}
	target := topicTarget{ChatID: chatID, ThreadID: m.MessageThreadID}
	reply := b.dispatch(ctx, target, strings.TrimSpace(m.Text))
	if reply != "" {
		if err := b.sendMessage(ctx, target.ChatID, target.ThreadID, reply); err != nil && ctx.Err() == nil {
			log.Printf("telegram reply(%d/%d): %v", target.ChatID, target.ThreadID, err)
		}
	}
}

// splitGoalMode reads an optional leading pipeline name from a /goal argument. modes are the project's pipeline
// names; without a match the whole argument is the goal and the mode is empty (the preset's default).
func splitGoalMode(arg string, modes []string) (mode, desc string) {
	arg = strings.TrimSpace(arg)
	first, rest, _ := strings.Cut(arg, " ")
	for _, m := range modes {
		if strings.EqualFold(first, m) {
			return m, strings.TrimSpace(rest)
		}
	}
	return "", arg
}

func (b *TelegramBot) dispatch(ctx context.Context, target topicTarget, text string) string {
	if !strings.HasPrefix(text, "/") {
		p, err := b.activeProject(target)
		if err != nil {
			return err.Error()
		}
		file, err := p.S.AddGoal(text)
		if err != nil {
			return "Gagal menambah goal: " + err.Error()
		}
		return fmt.Sprintf("🎯 Goal ditambahkan ke [%s]: %s\nPO akan segera merencanakannya.", p.Name, file)
	}

	parts := strings.SplitN(text, " ", 2)
	cmd := strings.ToLower(strings.SplitN(parts[0], "@", 2)[0])
	arg := ""
	if len(parts) > 1 {
		arg = strings.TrimSpace(parts[1])
	}

	switch cmd {
	case "/start", "/help":
		return strings.Join([]string{
			"🐝 Sabit Hive Bot (Antigravity CLI)",
			"",
			"/projects — daftar project",
			"/use <nama> — pilih & ikat project ke topic ini",
			"/newproject <nama> [preset] — buat project baru (preset default: software-engineering) & ikat ke topic ini",
			"/settopic <reports|escalations|off> [global] — jadikan topic ini channel report/eskalasi",
			"/topicinfo — lihat binding project & report topic ini",
			"/goal [mode] <deskripsi> — kirim goal baru (mode = pipeline project, mis. patch untuk perbaikan kecil; teks langsung = mode default)",
			"/status — status item & agen project aktif",
			"/runner [nama] — lihat atau ganti agent runner secara live",
			"/reply <BL-###> <jawaban> — jawab eskalasi",
			"/retry <GOAL-...> — ulangi goal yang stuck",
			"/pause | /resume — jeda atau lanjutkan scheduler",
		}, "\n")

	case "/runner":
		runners := supportedRunners()
		if arg == "" {
			cur := b.M.GetRunnerKind()
			st := b.M.CLIStatusFor(cur)
			status := "ok"
			if !st.OK {
				status = "error: " + st.Message
			}
			return fmt.Sprintf("🏃 Runner aktif: %s (%s)\nTersedia: %s\nGanti dengan: /runner <nama>", cur, status, strings.Join(runners, ", "))
		}
		if err := b.M.SetRunnerKind(arg); err != nil {
			return "Gagal mengganti runner: " + err.Error()
		}
		cur := b.M.GetRunnerKind()
		st := b.M.CLIStatusFor(cur)
		if !st.OK {
			return fmt.Sprintf("⚠️ Runner diganti ke %s (berlaku untuk run berikutnya), tetapi CLI belum siap: %s", cur, st.Message)
		}
		return fmt.Sprintf("✅ Runner diganti ke %s (live, berlaku untuk run berikutnya)", cur)

	case "/projects":
		infos := b.M.Info()
		if len(infos) == 0 {
			return "Belum ada project. Buat dengan /newproject <nama>"
		}
		b.mu.Lock()
		cur := b.selected[target]
		b.mu.Unlock()
		var lines []string
		for _, in := range infos {
			mark := "  "
			if in.Name == cur {
				mark = "▶ "
			}
			state := "idle"
			if in.Paused {
				state = "paused"
			} else if in.Running > 0 {
				state = fmt.Sprintf("running(%d)", in.Running)
			}
			lines = append(lines, fmt.Sprintf("%s%s — %s, %d items, %d escalated", mark, in.Name, state, in.Items, in.Escalated))
		}
		return strings.Join(lines, "\n")

	case "/use", "/bind":
		if arg == "" {
			return "Format: /use <nama-project>"
		}
		p := b.M.Get(arg)
		if p == nil {
			return fmt.Sprintf("Project %q tidak ditemukan. Lihat /projects", arg)
		}
		b.mu.Lock()
		b.selected[target] = p.Name
		b.projectTopics[p.Name] = target
		b.mu.Unlock()
		return fmt.Sprintf("📌 Topic ini diikat ke project %s (prompting & report).", p.Name)

	case "/newproject":
		if arg == "" {
			return "Format: /newproject <nama-project> [preset]"
		}
		pname, pset, _ := strings.Cut(arg, " ")
		p, err := b.M.CreateWith(pname, strings.TrimSpace(pset))
		if err != nil {
			return "Gagal membuat project: " + err.Error()
		}
		if target.ChatID < 0 {
			if threadID, err := b.createForumTopic(ctx, target.ChatID, p.Name); err == nil && threadID > 0 {
				newTarget := topicTarget{ChatID: target.ChatID, ThreadID: threadID}
				b.mu.Lock()
				b.selected[newTarget] = p.Name
				b.projectTopics[p.Name] = newTarget
				b.mu.Unlock()
				welcome := fmt.Sprintf("📌 Topic otomatis dibuat untuk project %s (API :%d, Web :%d).\nKirim goal langsung di topic ini!", p.Name, p.Meta.APIPort, p.Meta.WebPort)
				if err := b.sendMessage(ctx, newTarget.ChatID, newTarget.ThreadID, welcome); err != nil && ctx.Err() == nil {
					log.Printf("telegram welcome(%d/%d): %v", newTarget.ChatID, newTarget.ThreadID, err)
				}
				return fmt.Sprintf("✅ Project %s dibuat (API :%d, Web :%d) dan topic barunya siap dipakai.", p.Name, p.Meta.APIPort, p.Meta.WebPort)
			} else if err != nil {
				log.Printf("telegram createForumTopic(%d, %s): %v", target.ChatID, p.Name, err)
			}
		}
		b.mu.Lock()
		b.selected[target] = p.Name
		b.projectTopics[p.Name] = target
		b.mu.Unlock()
		return fmt.Sprintf("📌 Project %s dibuat (API :%d, Web :%d) dan diikat ke topic ini.", p.Name, p.Meta.APIPort, p.Meta.WebPort)

	case "/settopic":
		fields := strings.Fields(strings.ToLower(arg))
		if len(fields) == 0 {
			return "Format: /settopic <reports|escalations|off> [global]"
		}
		role := fields[0]
		isGlobal := len(fields) > 1 && fields[1] == "global"
		scope := "*"
		if !isGlobal {
			b.mu.Lock()
			sel := b.selected[target]
			b.mu.Unlock()
			if sel != "" {
				scope = sel
			}
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		switch role {
		case "reports", "escalations":
			b.reportTopics[scope+":"+role] = target
			if scope == "*" {
				return fmt.Sprintf("📣 Topic ini diset sebagai channel %s untuk semua project.", role)
			}
			return fmt.Sprintf("📣 Topic ini diset sebagai channel %s untuk project %s.", role, scope)
		case "off":
			delete(b.reportTopics, scope+":reports")
			delete(b.reportTopics, scope+":escalations")
			return fmt.Sprintf("🔕 Override report topic untuk scope %s dihapus.", scope)
		default:
			return "Pilihan role: reports, escalations, atau off."
		}

	case "/topicinfo":
		b.mu.Lock()
		sel := b.selected[target]
		var roles []string
		for k, v := range b.reportTopics {
			if v == target {
				roles = append(roles, k)
			}
		}
		b.mu.Unlock()
		if sel == "" {
			sel = "(belum dipilih)"
		}
		rtxt := "(default)"
		if len(roles) > 0 {
			rtxt = strings.Join(roles, ", ")
		}
		return fmt.Sprintf("ℹ️ Topic thread=%d\nProject aktif: %s\nChannel report: %s", target.ThreadID, sel, rtxt)

	case "/goal":
		if arg == "" {
			return "Format: /goal <deskripsi>"
		}
		p, err := b.activeProject(target)
		if err != nil {
			return err.Error()
		}
		mode, desc := splitGoalMode(arg, p.S.P.pipelineNames())
		if desc == "" {
			return "Format: /goal [" + strings.Join(p.S.P.pipelineNames(), "|") + "] <deskripsi>"
		}
		file, err := p.S.AddGoalMode(desc, mode)
		if err != nil {
			return "Gagal menambah goal: " + err.Error()
		}
		return fmt.Sprintf("🎯 Goal (%s) ditambahkan ke [%s]: %s", firstNonEmpty(mode, p.S.P.DefaultPipeline), p.Name, file)

	case "/status":
		p, err := b.activeProject(target)
		if err != nil {
			return err.Error()
		}
		items, _ := loadItems(p.Root)
		p.S.mu.Lock()
		paused, reason, running := p.S.paused, p.S.pauseReason, len(p.S.running)
		p.S.mu.Unlock()
		var lines []string
		lines = append(lines, fmt.Sprintf("📊 [%s] running=%d paused=%v %s", p.Name, running, paused, reason))
		for _, it := range items {
			lines = append(lines, fmt.Sprintf("- %s [%s/%s] (%s) %s", it.ID, it.Stage, it.Status, it.Owner, it.Title))
		}
		if len(items) == 0 {
			lines = append(lines, "(belum ada backlog item)")
		}
		return strings.Join(lines, "\n")

	case "/reply":
		rParts := strings.SplitN(arg, " ", 2)
		if len(rParts) < 2 || strings.TrimSpace(rParts[1]) == "" {
			return "Format: /reply <BL-###> <jawaban>"
		}
		p, err := b.activeProject(target)
		if err != nil {
			return err.Error()
		}
		id, ans := strings.TrimSpace(rParts[0]), strings.TrimSpace(rParts[1])
		if err := p.S.Answer(id, ans); err != nil {
			return "Gagal menjawab eskalasi: " + err.Error()
		}
		return fmt.Sprintf("✅ Balasan untuk %s dicatat. Agen akan melanjutkannya.", id)

	case "/retry":
		if arg == "" {
			return "Format: /retry <GOAL-...md>"
		}
		p, err := b.activeProject(target)
		if err != nil {
			return err.Error()
		}
		if err := p.S.RetryGoal(arg); err != nil {
			return "Gagal retry goal: " + err.Error()
		}
		return fmt.Sprintf("🔄 Goal %s dimasukkan kembali ke antrean.", arg)

	case "/pause":
		p, err := b.activeProject(target)
		if err != nil {
			return err.Error()
		}
		p.S.Pause("paused from Telegram")
		return fmt.Sprintf("⏸ [%s] dijeda.", p.Name)

	case "/resume":
		p, err := b.activeProject(target)
		if err != nil {
			return err.Error()
		}
		p.S.Resume()
		return fmt.Sprintf("▶️ [%s] dilanjutkan.", p.Name)

	default:
		return "Perintah tidak dikenal. Ketik /help untuk daftar perintah."
	}
}

/* ---------- Telegram Bot HTTP API ---------- */

type tgUpdate struct {
	UpdateID int64      `json:"update_id"`
	Message  *tgMessage `json:"message"`
}

type tgMessage struct {
	MessageID       int64  `json:"message_id"`
	MessageThreadID int64  `json:"message_thread_id,omitempty"`
	IsTopicMessage  bool   `json:"is_topic_message,omitempty"`
	Text            string `json:"text"`
	Chat            struct {
		ID int64 `json:"id"`
	} `json:"chat"`
}

func (b *TelegramBot) apiURL(method string) string {
	return fmt.Sprintf("%s/bot%s/%s", strings.TrimRight(b.BaseURL, "/"), b.Token, method)
}

func (b *TelegramBot) getUpdates(ctx context.Context, offset int64, timeoutSec int) ([]tgUpdate, error) {
	url := fmt.Sprintf("%s?offset=%d&timeout=%d&allowed_updates=%s", b.apiURL("getUpdates"), offset, timeoutSec, `["message"]`)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := b.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	var out struct {
		OK          bool       `json:"ok"`
		Result      []tgUpdate `json:"result"`
		Description string     `json:"description"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("decode getUpdates: %w", err)
	}
	if !out.OK {
		return nil, fmt.Errorf("telegram api: %s", out.Description)
	}
	return out.Result, nil
}

func (b *TelegramBot) createForumTopic(ctx context.Context, chatID int64, name string) (int64, error) {
	payload, _ := json.Marshal(map[string]any{
		"chat_id": chatID,
		"name":    name,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.apiURL("createForumTopic"), bytes.NewReader(payload))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.Client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return 0, err
	}
	var out struct {
		OK     bool `json:"ok"`
		Result struct {
			MessageThreadID int64 `json:"message_thread_id"`
		} `json:"result"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return 0, fmt.Errorf("decode createForumTopic: %w", err)
	}
	if !out.OK {
		return 0, fmt.Errorf("telegram api: %s", out.Description)
	}
	return out.Result.MessageThreadID, nil
}

func (b *TelegramBot) sendMessage(ctx context.Context, chatID, threadID int64, text string) error {
	for _, chunk := range splitChunks(text, 3800) {
		body := map[string]any{
			"chat_id": chatID,
			"text":    chunk,
		}
		if threadID > 0 {
			body["message_thread_id"] = threadID
		}
		payload, _ := json.Marshal(body)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.apiURL("sendMessage"), bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := b.Client.Do(req)
		if err != nil {
			return err
		}
		resp.Body.Close()
		if resp.StatusCode >= 300 {
			return fmt.Errorf("sendMessage status %d", resp.StatusCode)
		}
	}
	return nil
}

func splitChunks(s string, max int) []string {
	if len(s) <= max {
		return []string{s}
	}
	var out []string
	for len(s) > max {
		cut := strings.LastIndex(s[:max], "\n")
		if cut <= 0 {
			cut = max
		}
		out = append(out, s[:cut])
		s = strings.TrimLeft(s[cut:], "\n")
	}
	if s != "" {
		out = append(out, s)
	}
	return out
}
