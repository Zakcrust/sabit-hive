package main

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Event is one normalized thing that happened. Kinds: run_start, message,
// tool, tool_result, run_end, handoff, question, answer, escalation, system.
type Event struct {
	Seq     int64     `json:"seq"`
	TS      time.Time `json:"ts"`
	Run     string    `json:"run,omitempty"`
	Agent   string    `json:"agent,omitempty"`
	Item    string    `json:"item,omitempty"`
	Kind    string    `json:"kind"`
	Text    string    `json:"text,omitempty"`
	Detail  string    `json:"detail,omitempty"`
	Status  string    `json:"status,omitempty"`
	From    string    `json:"from,omitempty"`
	To      string    `json:"to,omitempty"`
	Credits float64   `json:"credits,omitempty"`
	Model   string    `json:"model,omitempty"`
}

const keepInMemory = 20000

type Hub struct {
	mu     sync.Mutex
	events []Event
	seq    int64
	subs   map[chan Event]struct{}
	file   *os.File
}

func newHub(root string) (*Hub, error) {
	dir := filepath.Join(root, ".swarm")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	p := filepath.Join(dir, "events.jsonl")
	h := &Hub{subs: map[chan Event]struct{}{}}
	if f, err := os.Open(p); err == nil {
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 16<<20)
		for sc.Scan() {
			var e Event
			if json.Unmarshal(sc.Bytes(), &e) == nil {
				h.events = append(h.events, e)
				if e.Seq > h.seq {
					h.seq = e.Seq
				}
			}
		}
		f.Close()
		if len(h.events) > keepInMemory {
			h.events = h.events[len(h.events)-keepInMemory:]
		}
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	h.file = f
	return h, nil
}

func (h *Hub) Emit(e Event) Event {
	h.mu.Lock()
	h.seq++
	e.Seq = h.seq
	if e.TS.IsZero() {
		e.TS = time.Now().UTC()
	}
	h.events = append(h.events, e)
	if len(h.events) > keepInMemory {
		h.events = h.events[len(h.events)-keepInMemory:]
	}
	if b, err := json.Marshal(e); err == nil && h.file != nil {
		h.file.Write(append(b, '\n'))
	}
	for c := range h.subs {
		select {
		case c <- e:
		default: // slow client: it can refetch with ?since=
		}
	}
	h.mu.Unlock()
	return e
}

// Since returns events with Seq > seq, at most limit (0 = all).
func (h *Hub) Since(seq int64, limit int) []Event {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []Event
	for _, e := range h.events {
		if e.Seq > seq {
			out = append(out, e)
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}

func (h *Hub) Run(run string) []Event {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []Event
	for _, e := range h.events {
		if e.Run == run {
			out = append(out, e)
		}
	}
	return out
}

func (h *Hub) Subscribe() (chan Event, func()) {
	c := make(chan Event, 256)
	h.mu.Lock()
	h.subs[c] = struct{}{}
	h.mu.Unlock()
	return c, func() {
		h.mu.Lock()
		delete(h.subs, c)
		h.mu.Unlock()
	}
}

func (h *Hub) LastSeq() int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.seq
}

// Close stops writing to the event log file.
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.file != nil {
		h.file.Close()
		h.file = nil
	}
}
