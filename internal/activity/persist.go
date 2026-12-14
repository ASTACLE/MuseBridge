package activity

import (
	"bufio"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/atomicfile"
)

// persist.go: tasks survive a restart in tasks.json; events are
// stored per task in events.jsonl (appended on record, compacted
// on load). Legacy tasks.json with embedded events migrates.

type persistedState struct {
	Tasks      []*Task           `json:"tasks"`
	Events     []Event           `json:"events,omitempty"`
	TaskSeq    int64             `json:"task_seq"`
	NextID     int64             `json:"next_id"`
	FileClaims map[string]string `json:"file_claims,omitempty"`
	StallStats StallStats        `json:"stall_stats,omitempty"`
}

func (s *Store) appendEventLocked(e Event) {
	if s.eventsByTask == nil {
		s.eventsByTask = map[string][]Event{}
	}
	bucket := append(s.eventsByTask[e.TaskID], e)
	limit := maxEventsPerTask
	if e.TaskID == "" {
		limit = maxOrphanEvents
	}
	if len(bucket) > limit {
		bucket = bucket[len(bucket)-limit:]
	}
	s.eventsByTask[e.TaskID] = bucket
	if s.eventsPath != "" {
		data, err := json.Marshal(e)
		if err != nil {
			log.Printf("activity: marshal event: %v", err)
		} else if err := os.MkdirAll(filepath.Dir(s.eventsPath), 0o755); err != nil {
			log.Printf("activity: events dir: %v", err)
		} else if f, err := os.OpenFile(s.eventsPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err != nil {
			log.Printf("activity: open events log: %v", err)
		} else {
			if _, err := f.Write(append(data, '\n')); err != nil {
				log.Printf("activity: append event: %v", err)
			}
			_ = f.Close()
		}
	}
}

func (s *Store) allEventsLocked() []Event {
	// Snapshot collects events before it sweeps tasks, so an
	// auto-continue release already effective would be missing
	// from that snapshot's stream while the task already reads
	// running (the note lagged one poll behind its own state).
	// Sweep first here — idempotent, tasksSnapshotLocked's own
	// sweep then no-ops — so one snapshot is self-consistent.
	s.sweepStalledLocked(time.Now().UTC())
	total := 0
	for _, b := range s.eventsByTask {
		total += len(b)
	}
	all := make([]Event, 0, total)
	for _, b := range s.eventsByTask {
		all = append(all, b...)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].ID < all[j].ID })
	return all
}

// EventsPage returns one task's events oldest-first with paging.
func (s *Store) EventsPage(taskID string, offset, limit int) ([]Event, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	bucket := s.eventsByTask[taskID]
	total := len(bucket)
	if offset < 0 {
		offset = 0
	}
	if offset > total {
		offset = total
	}
	end := total
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}
	out := make([]Event, end-offset)
	for i, e := range bucket[offset:end] {
		out[i] = cloneEvent(e)
	}
	return out, total
}

// RecentTaskEvents returns a task's last n events, oldest first.
func (s *Store) RecentTaskEvents(taskID string, n int) []Event {
	events, total := s.EventsPage(taskID, 0, 0)
	if n > 0 && total > n {
		return events[total-n:]
	}
	return events
}

func (s *Store) persistLocked() {
	if s.tasksPath == "" {
		return
	}
	claims := make(map[string]string, len(s.fileClaims))
	for path, owner := range s.fileClaims {
		claims[path] = owner
	}
	st := persistedState{TaskSeq: s.taskSeq, NextID: s.nextID, FileClaims: claims, StallStats: s.stallStats}
	for _, t := range s.tasks {
		cp := cloneTask(t)
		st.Tasks = append(st.Tasks, &cp)
	}
	data, err := json.Marshal(st)
	if err != nil {
		log.Printf("musebridge: tasks marshal failed: %v", err)
		return
	}
	if err := os.MkdirAll(filepath.Dir(s.tasksPath), 0o755); err != nil {
		log.Printf("musebridge: tasks dir create failed: %v", err)
		return
	}
	if err := atomicfile.Write(s.tasksPath, data, 0o600); err != nil {
		// Never swallow: memory thinks it saved, restart would lose
		// tasks with no trace of why.
		log.Printf("musebridge: tasks persist failed: %v", err)
	}
}

func (s *Store) loadPersisted() {
	if s.eventsByTask == nil {
		s.eventsByTask = map[string][]Event{}
	}
	var legacy []Event
	if s.tasksPath != "" {
		if data, err := os.ReadFile(s.tasksPath); err == nil {
			var st persistedState
			if json.Unmarshal(data, &st) == nil {
				s.tasks = map[string]*Task{}
				for _, t := range st.Tasks {
					s.tasks[t.ID] = t
				}
				legacy = st.Events
				s.taskSeq = st.TaskSeq
				s.nextID = st.NextID
				s.fileClaims = st.FileClaims
				s.stallStats = st.StallStats
			}
		}
	}
	if s.fileClaims == nil {
		s.fileClaims = map[string]string{}
	}
	loaded := false
	if s.eventsPath != "" {
		if f, err := os.Open(s.eventsPath); err == nil {
			sc := bufio.NewScanner(f)
			sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
			for sc.Scan() {
				var e Event
				if json.Unmarshal(sc.Bytes(), &e) == nil && e.ID > 0 {
					s.ingestLoadedLocked(e)
					loaded = true
				}
			}
			_ = f.Close()
		}
	}
	if !loaded {
		for _, e := range legacy {
			s.ingestLoadedLocked(e)
		}
	}
	s.backfillAutoNoteEventsLocked()
	s.compactEventsLocked()
}

func (s *Store) ingestLoadedLocked(e Event) {
	bucket := append(s.eventsByTask[e.TaskID], e)
	limit := maxEventsPerTask
	if e.TaskID == "" {
		limit = maxOrphanEvents
	}
	if len(bucket) > limit {
		bucket = bucket[len(bucket)-limit:]
	}
	s.eventsByTask[e.TaskID] = bucket
	if e.ID > s.nextID {
		s.nextID = e.ID
	}
}

func (s *Store) compactEventsLocked() {
	if s.eventsPath == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(s.eventsPath), 0o755)
	tmp := s.eventsPath + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return
	}
	w := bufio.NewWriter(f)
	for _, e := range s.allEventsLocked() {
		if data, err := json.Marshal(e); err == nil {
			_, _ = w.Write(append(data, '\n'))
		}
	}
	if err := w.Flush(); err != nil {
		log.Printf("musebridge: events compact flush failed: %v", err)
	}
	_ = f.Close()
	_ = os.Chmod(tmp, 0o600)
	if err := os.Rename(tmp, s.eventsPath); err != nil {
		log.Printf("musebridge: events compact rename failed: %v", err)
	}
}
