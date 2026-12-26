package limit

import (
	"maps"
	"sync"
	"time"
)

// mostBuckets keeps somebody with very many addresses from filling the memory.
const mostBuckets = 100_000

// local counts in the memory of this program.
type local struct {
	mu   sync.Mutex
	full map[string]int64 // when each bucket will be full again, in microseconds
}

func (l *local) wait(b bucket, at time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := at.UnixMicro()
	full := max(l.full[b.key], now)
	if wait := full + b.step()*int64(max(b.cost, 1)) - now - b.most(); wait > 0 {
		return time.Duration(wait) * time.Microsecond
	}
	if b.cost > 0 {
		if len(l.full) >= mostBuckets {
			maps.DeleteFunc(l.full, func(_ string, full int64) bool { return full <= now })
			if len(l.full) >= mostBuckets {
				clear(l.full)
			}
		}
		l.full[b.key] = full + b.step()*int64(b.cost)
	}
	return 0
}
