package activity

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// persist.go: tasks + activity events survive a MuseBridge
// restart (2026-12-09). Stored under the data dir as tasks.json
// (0600). Contains token ids only, never token plaintext.

type persistedState struct {
	Tasks      []*Task           `json:"tasks"`
	Events     []Event           `json:"events"`
	TaskSeq    int64             `json:"task_seq"`
	NextID     int64             `json:"next_id"`
	FileClaims map[string]string `json:"file_claims,omitempty"`
}

func (s *Store) persistLocked() {
	if s.tasksPath == "" {
		return
	}
	st := persistedState{TaskSeq: s.taskSeq, NextID: s.nextID, FileClaims: s.fileClaims}
	for _, t := range s.tasks {
		cp := *t
		st.Tasks = append(st.Tasks, &cp)
	}
	st.Events = append(st.Events, s.events...)
	data, err := json.Marshal(st)
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(s.tasksPath), 0o755)
	tmp := s.tasksPath + ".tmp"
	if os.WriteFile(tmp, data, 0o600) == nil {
		_ = os.Rename(tmp, s.tasksPath)
	}
}

func (s *Store) loadPersisted() {
	if s.tasksPath == "" {
		return
	}
	data, err := os.ReadFile(s.tasksPath)
	if err != nil {
		return
	}
	var st persistedState
	if json.Unmarshal(data, &st) != nil {
		return
	}
	s.tasks = map[string]*Task{}
	for _, t := range st.Tasks {
		s.tasks[t.ID] = t
	}
	s.events = st.Events
	if len(s.events) > maxEvents {
		s.events = s.events[len(s.events)-maxEvents:]
	}
	s.taskSeq = st.TaskSeq
	s.nextID = st.NextID
	s.fileClaims = st.FileClaims
	if s.fileClaims == nil {
		s.fileClaims = map[string]string{}
	}
}
