package gateway

import (
	"io"
	"log"
	"os"
	"strconv"
	"sync"
	"time"
)

// File-relay limits. The relay shares the same EasyTier channel as
// reports and heartbeats, so one node pushing big files must not be
// able to saturate it or fill the disk. Layered caps, following the
// usual upload-endpoint practice of budgeting bytes, slots and rate
// separately (community/industry convention; excess concurrency is
// refused 429 + Retry-After per RFC 6585/9110):
//
//   - single file size cap (default 256 MiB, as before);
//   - total spool quota (default 1 GiB, as before);
//   - concurrent transfers per node (default 2) and globally
//     (default 4) — uploads count against the sender, downloads
//     against the receiver;
//   - per-transfer byte pacing (default 16 MiB/s; aggregate is
//     bounded by pacing × global concurrency). 0 disables pacing.
//
// Every value is overridable by environment variable so the owner can
// tune without a rebuild; invalid values fall back to the default.
type meshLimits struct {
	maxFileBytes    int64
	spoolQuota      int64
	perNode         int
	global          int
	rateBytesPerSec int64
}

const (
	defaultMeshMaxFileBytes = 256 << 20
	defaultMeshSpoolQuota   = 1 << 30
	defaultMeshPerNode      = 2
	defaultMeshGlobal       = 4
	defaultMeshRateBPS      = 16 << 20
)

func meshLimitsFromEnv() meshLimits {
	return meshLimits{
		maxFileBytes:    meshEnvInt64("MUSEBRIDGE_MESH_MAX_FILE_BYTES", defaultMeshMaxFileBytes, 1),
		spoolQuota:      meshEnvInt64("MUSEBRIDGE_MESH_SPOOL_QUOTA_BYTES", defaultMeshSpoolQuota, 1),
		perNode:         int(meshEnvInt64("MUSEBRIDGE_MESH_MAX_TRANSFERS_PER_NODE", defaultMeshPerNode, 1)),
		global:          int(meshEnvInt64("MUSEBRIDGE_MESH_MAX_TRANSFERS_GLOBAL", defaultMeshGlobal, 1)),
		rateBytesPerSec: meshEnvInt64("MUSEBRIDGE_MESH_TRANSFER_RATE_BPS", defaultMeshRateBPS, 0),
	}
}

func meshEnvInt64(name string, def, min int64) int64 {
	v := os.Getenv(name)
	if v == "" {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < min {
		log.Printf("musebridge: ignoring invalid %s=%q, using default %d", name, v, def)
		return def
	}
	return n
}

// transferLimiter counts in-flight relay transfers. Acquire is
// non-blocking: excess transfers are refused, never queued, so a
// burst cannot pile up goroutines behind the report channel.
type transferLimiter struct {
	mu      sync.Mutex
	global  int
	perNode map[string]int
}

func newTransferLimiter() *transferLimiter {
	return &transferLimiter{perNode: map[string]int{}}
}

// acquire takes a slot for nodeID if both caps allow it. The returned
// release func must be called exactly once when the transfer ends.
func (l *transferLimiter) acquire(nodeID string, limits meshLimits) (func(), bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.global >= limits.global || l.perNode[nodeID] >= limits.perNode {
		return nil, false
	}
	l.global++
	l.perNode[nodeID]++
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.global--
		if l.perNode[nodeID]--; l.perNode[nodeID] <= 0 {
			delete(l.perNode, nodeID)
		}
	}, true
}

// pacedReader throttles a stream to a byte rate with a small initial
// burst (a quarter second of rate, capped at 256 KiB) so small files
// are not slowed at all. It is a simple leaky-bucket pacer: enough
// for a mailbox relay, no token-bucket dependency needed.
type pacedReader struct {
	r     io.Reader
	rate  int64 // bytes per second, <=0 means unpaced
	burst int64
	start time.Time
	read  int64
	now   func() time.Time
	sleep func(time.Duration)
}

func newPacedReader(r io.Reader, rate int64) io.Reader {
	if rate <= 0 {
		return r
	}
	burst := rate / 4
	if burst > 256<<10 {
		burst = 256 << 10
	}
	if burst < 1 {
		burst = 1
	}
	return &pacedReader{r: r, rate: rate, burst: burst, now: time.Now, sleep: time.Sleep}
}

func (p *pacedReader) Read(buf []byte) (int, error) {
	if p.start.IsZero() {
		p.start = p.now()
	}
	// Never read more than the burst allowance in one go, so pacing
	// granularity stays fine even with io.Copy's 32 KiB buffer.
	if int64(len(buf)) > p.burst {
		buf = buf[:p.burst]
	}
	n, err := p.r.Read(buf)
	if n > 0 {
		p.read += int64(n)
		if over := p.read - p.burst; over > 0 {
			target := p.start.Add(time.Duration(over) * time.Second / time.Duration(p.rate))
			if wait := target.Sub(p.now()); wait > 0 {
				p.sleep(wait)
			}
		}
	}
	return n, err
}
