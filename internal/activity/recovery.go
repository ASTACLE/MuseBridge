package activity

import "time"

// recovery.go: stall auto-recovery lease (2026-12-13 phase 3).
// A running/stalled task whose heartbeat is older than the stall
// threshold may be claimed by the watchdog exactly once per lease
// window; the claim hands back a context pack so a recovery agent
// continues under the original task_id. Waiting/paused/stopped/
// done tasks are never claimed. At most MaxRecoveries automatic
// claims; after that the watchdog escalates to the user instead
// of retrying forever.

const MaxRecoveries = 2
const RecoveryLease = 10 * time.Minute

type RecoveryClaim struct {
	Claimed    bool    `json:"claimed"`
	Escalate   bool    `json:"escalate,omitempty"`
	Reason     string  `json:"reason,omitempty"`
	Task       *Task   `json:"task,omitempty"`
	Events     []Event `json:"recent_events,omitempty"`
	Recoveries int     `json:"recoveries"`
}

// ClaimRecovery attempts to lease a stalled task for recovery.
// minStall is the heartbeat age required (watchdog passes
// StalledAfter; tests may pass 0 on their own task).
func (s *Store) ClaimRecovery(taskID, tokenID string, minStall time.Duration) RecoveryClaim {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[taskID]
	if !ok {
		return RecoveryClaim{Reason: "task not found"}
	}
	if t.TokenID != tokenID {
		return RecoveryClaim{Reason: "task belongs to a different token"}
	}
	now := time.Now().UTC()
	switch t.Status {
	case TaskRunning, TaskStalled:
	default:
		return RecoveryClaim{Reason: "status " + t.Status + " is never auto-recovered", Recoveries: t.RecoveryCount}
	}
	if now.Sub(t.LastSeenAt()) < minStall {
		return RecoveryClaim{Reason: "heartbeat still fresh", Recoveries: t.RecoveryCount}
	}
	if t.RecoveryLeaseUntil != nil && now.Before(*t.RecoveryLeaseUntil) {
		return RecoveryClaim{Reason: "recovery lease still held", Recoveries: t.RecoveryCount}
	}
	if t.RecoveryCount >= MaxRecoveries {
		if !t.RecoveryEscalated {
			t.RecoveryEscalated = true
			s.bumpLocked()
			s.persistLocked()
			return RecoveryClaim{Escalate: true, Reason: "自动恢复已达上限仍停滞", Recoveries: t.RecoveryCount, Task: copyTask(t)}
		}
		return RecoveryClaim{Reason: "already escalated", Recoveries: t.RecoveryCount}
	}
	t.RecoveryCount++
	lease := now.Add(RecoveryLease)
	t.RecoveryLeaseUntil = &lease
	t.Status = TaskRunning
	t.FinishedAt = nil
	t.LastActivityAt = now
	t.LastReportAt = now
	taskCopy := copyTask(t)
	bucket := s.eventsByTask[taskID]
	recent := bucket
	if len(recent) > 20 {
		recent = recent[len(recent)-20:]
	}
	events := make([]Event, len(recent))
	copy(events, recent)
	s.bumpLocked()
	s.persistLocked()
	return RecoveryClaim{Claimed: true, Task: taskCopy, Events: events, Recoveries: t.RecoveryCount}
}

func copyTask(t *Task) *Task {
	cp := cloneTask(t)
	return &cp
}

// StalledTasks lists running/stalled tasks past the heartbeat
// threshold for this token (watchdog scan; read-only).
func (s *Store) StalledTasks(tokenID string, minStall time.Duration) []Task {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	var out []Task
	for _, t := range s.tasks {
		if t.TokenID != tokenID {
			continue
		}
		if t.Status != TaskRunning && t.Status != TaskStalled {
			continue
		}
		if now.Sub(t.LastSeenAt()) >= minStall {
			out = append(out, cloneTask(t))
		}
	}
	return out
}
