package activity

import (
	"strings"
	"time"
)

// control.go: user steering of a running task (2026-12-09 feedback
// stream direction). The task page is a console, not just an
// observer: the user can send a directive, pause, resume or stop.
// Directives are delivered at the gate: the agent's next report
// response carries them, and a write/exec call made while a
// directive is pending is refused once with the directive text in
// the error, so steering cannot be silently ignored.

const (
	TaskPaused  = "paused"
	TaskStopped = "stopped"
)

// Directive is one user steering instruction waiting for delivery.
type Directive struct {
	Text string    `json:"text"`
	At   time.Time `json:"at"`
	// Source marks machine-queued directives (e.g. stall-feedback)
	// so they can be refreshed/cleared without touching the user's.
	Source string `json:"source,omitempty"`
}

// AddDirective queues a user directive on a task.
func (s *Store) AddDirective(id, text string) (Task, bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return Task{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok {
		return Task{}, false
	}
	// Steering is not agent activity: do not refresh the
	// silence clock, or a correction masks a real stall.
	t.Directives = append(t.Directives, Directive{Text: text, At: time.Now().UTC(), Source: "user"})
	s.bumpLocked()
	s.persistLocked()
	return cloneTask(t), true
}

// TakeDirectives consumes pending directives (delivery point).
func (s *Store) TakeDirectives(id string) []Directive {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok || len(t.Directives) == 0 {
		return nil
	}
	out := t.Directives
	t.Directives = nil
	s.bumpLocked()
	s.persistLocked()
	return out
}

// PendingDirectives peeks without consuming.
func (s *Store) PendingDirectives(id string) []Directive {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.tasks[id]; ok {
		return append([]Directive(nil), t.Directives...)
	}
	return nil
}

// SetTaskControl applies pause/resume/stop from the local UI.
// Stop is terminal and releases file claims; pause keeps claims.
func (s *Store) SetTaskControl(id, action string) (Task, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok {
		return Task{}, false
	}
	now := time.Now().UTC()
	switch action {
	case "pause":
		if t.Status == TaskRunning {
			t.Status = TaskPaused
			t.PausedAt = &now
		}
	case "resume":
		if t.Status == TaskPaused {
			t.Status = TaskRunning
			if t.PausedAt != nil {
				t.PausedTotalMs += now.Sub(*t.PausedAt).Milliseconds()
				t.PausedAt = nil
			}
			t.LastReportAt = now // grace period after resume
		}
	case "stop":
		if t.Status == TaskRunning || t.Status == TaskPaused || t.Status == TaskWaiting {
			clearWaitingLocked(t, now)
			if t.PausedAt != nil {
				t.PausedTotalMs += now.Sub(*t.PausedAt).Milliseconds()
				t.PausedAt = nil
			}
			t.Status = TaskStopped
			t.FinishedAt = &now
			t.Waiting = ""
			for path, owner := range s.fileClaims {
				if owner == id {
					delete(s.fileClaims, path)
				}
			}
		}
	default:
		return Task{}, false
	}
	t.LastActivityAt = now
	s.bumpLocked()
	s.persistLocked()
	return cloneTask(t), true
}

// DeleteTask removes one history task (done/stopped/paused).
// Running tasks must be stopped first. Its events go with it so
// the stream does not keep orphan rows.
func (s *Store) DeleteTask(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok || t.Status == TaskRunning || t.Status == TaskWaiting {
		return false
	}
	delete(s.tasks, id)
	delete(s.eventsByTask, id)
	for path, owner := range s.fileClaims {
		if owner == id {
			delete(s.fileClaims, path)
		}
	}
	s.bumpLocked()
	s.persistLocked()
	return true
}

// ClearFinishedTasks removes every history task (done/stopped/
// stalled/closeable). Running/waiting/paused tasks are untouched:
// a paused task is meant to be resumed, not swept as history.
func (s *Store) ClearFinishedTasks() int {
	s.mu.Lock()
	ids := []string{}
	for id, t := range s.tasks {
		if t.Status != TaskRunning && t.Status != TaskWaiting && t.Status != TaskPaused {
			ids = append(ids, id)
		}
	}
	s.mu.Unlock()
	n := 0
	for _, id := range ids {
		if s.DeleteTask(id) {
			n++
		}
	}
	return n
}
