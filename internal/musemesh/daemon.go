package musemesh

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// Daemon is the running node: network child process, sentinel loop,
// heartbeat loop, and the loopback API the local Muse process uses.
//
// Loopback API (127.0.0.1 only, no credentials leave the machine):
//
//	GET  /status    node + network + MB reachability, honestly split
//	POST /report    forward a report payload to MuseBridge
//	POST /watch     {dir, task_id} set sentinel target
//	POST /knock     {code} pairing exchange (blocks until MB decides)
type Daemon struct {
	home  string
	cfg   Config
	store *IdentityStore
	mb    *MBClient
	net   *NetworkManager
	log   *log.Logger

	mu sync.Mutex
	// identity is atomic, not mu-guarded: the MB/network secret
	// callbacks run under other locks, and locking mu there created
	// an AB-BA order with NetworkManager.mu (independent review).
	identity   atomic.Pointer[Identity]
	mbOK       bool
	mbChecked  time.Time
	mbErr      string
	watchDir   string
	taskID     string
	lastChange time.Time
	changes    int
}

func NewDaemon(home string, cfg Config, logger *log.Logger) (*Daemon, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	d := &Daemon{
		home: home, cfg: cfg, log: logger,
		store:    NewIdentityStore(home),
		watchDir: cfg.WatchDir, taskID: cfg.TaskID,
	}
	if id, err := d.store.Load(); err == nil {
		d.identity.Store(&id)
	} else {
		d.identity.Store(&Identity{})
	}
	d.mb = NewMBClient(cfg.MBURL, func() string { return d.identity.Load().AccessKey })
	d.net = NewNetworkManager(cfg.Network, func() string { return d.identity.Load().LinkSecret })
	d.net.Home = home
	return d, nil
}

// Identity returns a copy of the loaded identity (callers must not log it).
func (d *Daemon) Identity() Identity { return *d.identity.Load() }

// SaveIdentity persists new credential material and swaps it in.
func (d *Daemon) SaveIdentity(id Identity) error {
	if err := d.store.Save(id); err != nil {
		return err
	}
	d.identity.Store(&id)
	return nil
}

// Status is the /status payload.
func (d *Daemon) Status() map[string]any {
	netStatus := d.net.Status() // before d.mu: lock order is net -> daemon nowhere
	d.mu.Lock()
	defer d.mu.Unlock()
	return map[string]any{
		"node":         d.cfg.NodeName,
		"onboarded":    d.identity.Load().Ready(),
		"mb_url":       d.cfg.MBURL,
		"mb_reachable": d.mbOK,
		"mb_checked":   d.mbChecked,
		"mb_error":     d.mbErr,
		"network":      netStatus,
		"watch_dir":    d.watchDir,
		"task_id":      d.taskID,
		"last_change":  d.lastChange,
		"changes":      d.changes,
	}
}

func (d *Daemon) checkMB(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_, err := d.mb.Health(ctx)
	d.mu.Lock()
	d.mbChecked = time.Now()
	d.mbOK = err == nil
	if err != nil {
		d.mbErr = err.Error()
	} else {
		d.mbErr = ""
	}
	d.mu.Unlock()
}

// Run starts everything and blocks until ctx ends. Network start
// failure is reported in status, not fatal: the local API must stay up
// so Muse can see and report the honest state.
func (d *Daemon) Run(ctx context.Context) error {
	if d.cfg.Network.Enabled {
		if err := d.net.Start(ctx); err != nil {
			d.log.Printf("musemesh: network not started: %v", err)
		}
		defer d.net.Stop()
	}
	d.checkMB(ctx)

	mux := http.NewServeMux()
	mux.HandleFunc("/status", d.handleStatus)
	mux.HandleFunc("/report", d.handleReport)
	mux.HandleFunc("/watch", d.handleWatch)
	mux.HandleFunc("/knock", d.handleKnock)
	srv := &http.Server{Addr: d.cfg.Listen, Handler: mux}
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()
	go d.sentinelLoop(ctx)
	go d.heartbeatLoop(ctx)
	d.log.Printf("musemesh: node %q listening on %s, mb %s", d.cfg.NodeName, d.cfg.Listen, d.cfg.MBURL)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (d *Daemon) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusOK, d.Status())
}

func (d *Daemon) handleReport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
		return
	}
	var payload map[string]any
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad json: " + err.Error()})
		return
	}
	out, err := d.mb.Report(r.Context(), payload)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "mb": out})
		return
	}
	if tid, ok := out["task_id"].(string); ok && tid != "" {
		d.mu.Lock()
		d.taskID = tid
		d.mu.Unlock()
	}
	writeJSON(w, http.StatusOK, out)
}

func (d *Daemon) handleWatch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
		return
	}
	var req struct {
		Dir    string `json:"dir"`
		TaskID string `json:"task_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad json: " + err.Error()})
		return
	}
	d.mu.Lock()
	if req.Dir != "" {
		d.watchDir = req.Dir
	}
	if req.TaskID != "" {
		d.taskID = req.TaskID
	}
	d.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (d *Daemon) handleKnock(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Code == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "code required"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Minute)
	defer cancel()
	res, err := d.mb.KnockWait(ctx, req.Code, d.cfg.NodeName, d.cfg.Device)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"approved": res.Approved, "gateway": res.Gateway,
		"network_enabled": res.NetworkEnabled, "next": res.Next,
	})
}

// sentinelLoop polls the watched directory and reports only real
// changes. Without a task_id it still tracks changes for /status.
func (d *Daemon) sentinelLoop(ctx context.Context) {
	var prev Snapshot
	ticker := time.NewTicker(time.Duration(d.cfg.SentinelSec) * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		d.mu.Lock()
		dir, taskID := d.watchDir, d.taskID
		d.mu.Unlock()
		if dir == "" {
			prev = nil
			continue
		}
		snap := TakeSnapshot(dir)
		if prev != nil {
			if changed := Diff(prev, snap); len(changed) > 0 {
				d.mu.Lock()
				d.lastChange = time.Now()
				d.changes += len(changed)
				d.mu.Unlock()
				if taskID != "" {
					detail := SentinelDetail(dir, changed)
					hctx, cancel := context.WithTimeout(ctx, 15*time.Second)
					if _, err := d.mb.Heartbeat(hctx, taskID, "local-work", detail, len(changed)); err != nil {
						d.log.Printf("musemesh: sentinel heartbeat failed: %v", err)
					}
					cancel()
				}
			}
		}
		prev = snap
	}
}

// heartbeatLoop keeps MB reachability fresh and, when a task is
// active, sends an honest alive tick (files_changed=0, phase "alive":
// liveness only, never counted as progress).
func (d *Daemon) heartbeatLoop(ctx context.Context) {
	ticker := time.NewTicker(time.Duration(d.cfg.HeartbeatSec) * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		d.checkMB(ctx)
		// Self-heal the network child if it died.
		if d.cfg.Network.Enabled && !d.net.Status().Running {
			if err := d.net.Start(ctx); err != nil {
				d.log.Printf("musemesh: network restart failed: %v", err)
			}
		}
		d.mu.Lock()
		taskID := d.taskID
		onboarded := d.identity.Load().Ready()
		watchDir, lastChange, changes := d.watchDir, d.lastChange, d.changes
		d.mu.Unlock()
		if onboarded {
			nctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			err := d.mb.NodeStatus(nctx, map[string]any{
				"version": Version, "virtual_ip": d.cfg.Network.VirtualIP,
				"network_up": d.net.Status().Running, "watch_dir": watchDir,
				"task_id": taskID, "last_change": lastChange, "changes": changes,
			})
			if err != nil {
				d.log.Printf("musemesh: node status post failed: %v", err)
			}
			cancel()
		}
		if taskID != "" {
			hctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			if _, err := d.mb.Heartbeat(hctx, taskID, "alive", fmt.Sprintf("节点 %s 在线", d.cfg.NodeName), 0); err != nil {
				d.log.Printf("musemesh: heartbeat failed: %v", err)
			}
			cancel()
		}
	}
}
