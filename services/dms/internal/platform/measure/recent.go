package measure

import (
	"sync"
	"syscall"
	"time"
)

// Recent is what happened in the last five minutes, and how full the disk is. Every program
// writes it down with its signs of life.
type Recent struct {
	Requests     int64   `json:"requests"`
	Failed       int64   `json:"failed"`        // because of a mistake or a problem of ours
	Slow         int64   `json:"slow"`          // took longer than two seconds; uploads and downloads do not count
	RefusedLinks int64   `json:"refused_links"` // see dms_links_refused_total
	FailedLogins int64   `json:"failed_logins"` // see dms_logins_failed_total
	DiskUsed     float64 `json:"disk_used"`     // from 0 to 1, of the disk on which the program runs; 0: unknown
}

const (
	all = iota
	failed
	slow
	links
	logins
	kinds
)

// minutes is how far a look back reaches.
const minutes = 5

// window counts by minute.
type window struct {
	mu     sync.Mutex
	minute [minutes]int64 // which one each row is about
	count  [minutes][kinds]int64
	now    func() time.Time
}

var recent = window{now: time.Now}

func (w *window) add(kind int, n int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	m := w.now().Unix() / 60
	row := m % minutes
	if w.minute[row] != m {
		w.minute[row], w.count[row] = m, [kinds]int64{}
	}
	w.count[row][kind] += n
}

func (w *window) sum() (out [kinds]int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	m := w.now().Unix() / 60
	for row, minute := range w.minute {
		if m-minute < minutes {
			for kind, n := range w.count[row] {
				out[kind] += n
			}
		}
	}
	return out
}

// Look returns what this program has seen lately.
func Look() Recent {
	n := recent.sum()
	return Recent{Requests: n[all], Failed: n[failed], Slow: n[slow], RefusedLinks: n[links], FailedLogins: n[logins], DiskUsed: diskUsed("/")}
}

// diskUsed is what df calls Use%.
func diskUsed(path string) float64 {
	var s syscall.Statfs_t
	if err := syscall.Statfs(path, &s); err != nil {
		return 0
	}
	used := float64(s.Blocks) - float64(s.Bfree)
	if used+float64(s.Bavail) <= 0 {
		return 0
	}
	return used / (used + float64(s.Bavail))
}
