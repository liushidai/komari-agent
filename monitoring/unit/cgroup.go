package monitoring

import (
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The mount root can differ from the process path in a cgroup namespace.
type unifiedGroup struct{ dir, mount string }

var localGroup = sync.OnceValue(func() unifiedGroup {
	if runtime.GOOS != "linux" {
		return unifiedGroup{}
	}
	membership, _ := os.ReadFile("/proc/self/cgroup")
	mounts, _ := os.ReadFile("/proc/self/mountinfo")
	return locateGroup(string(membership), string(mounts))
})

func locateGroup(membership, mounts string) unifiedGroup {
	var member string
	for _, line := range strings.Split(membership, "\n") {
		if path, ok := strings.CutPrefix(line, "0::"); ok && filepath.IsAbs(path) && filepath.Clean(path) == path {
			member = path
			break
		}
	}
	if member == "" {
		return unifiedGroup{}
	}
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, "\\")
	for _, line := range strings.Split(mounts, "\n") {
		left, right, ok := strings.Cut(line, " - ")
		fields := strings.Fields(left)
		if !ok || !strings.HasPrefix(right, "cgroup2 ") || len(fields) < 5 {
			continue
		}
		root, mount := unescape.Replace(fields[3]), unescape.Replace(fields[4])
		rel, err := filepath.Rel(root, member)
		if member == "/" {
			return unifiedGroup{mount, mount}
		}
		if err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
			return unifiedGroup{filepath.Join(mount, rel), mount}
		}
	}
	return unifiedGroup{}
}

// Walk only the hierarchy visible from this mount.
func (g unifiedGroup) directories(yield func(string) bool) {
	for dir := g.dir; dir != ""; dir = filepath.Dir(dir) {
		if !yield(dir) || dir == g.mount || dir == filepath.Dir(dir) {
			return
		}
	}
}

func (g unifiedGroup) cpuQuota() float64 {
	limit := math.Inf(1)
	for dir := range g.directories {
		raw, _ := os.ReadFile(filepath.Join(dir, "cpu.max"))
		fields := strings.Fields(string(raw))
		if len(fields) != 2 {
			continue
		}
		quota, qerr := strconv.ParseUint(fields[0], 10, 64)
		period, perr := strconv.ParseUint(fields[1], 10, 64)
		if qerr == nil && perr == nil && quota > 0 && period > 0 {
			limit = math.Min(limit, float64(quota)/float64(period))
		}
	}
	return limit
}

func readUint(path string) (uint64, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64)
}

type cpuSample struct {
	sync.Mutex
	at    time.Time
	usec  uint64
	quota float64
}

var groupSample cpuSample

func (s *cpuSample) percent(now time.Time, usec uint64, quota float64) float64 {
	s.Lock()
	defer s.Unlock()
	var percent float64
	if !s.at.IsZero() && now.After(s.at) && usec >= s.usec && quota == s.quota {
		percent = math.Min(100, float64(usec-s.usec)/(now.Sub(s.at).Seconds()*1e6*quota)*100)
	}
	s.at, s.usec, s.quota = now, usec, quota
	return percent
}
func (g unifiedGroup) usage(quota float64) float64 {
	raw, _ := os.ReadFile(filepath.Join(g.dir, "cpu.stat"))
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "usage_usec" {
			if v, err := strconv.ParseUint(fields[1], 10, 64); err == nil {
				return groupSample.percent(time.Now(), v, quota)
			}
		}
	}
	return 0
}

func (g unifiedGroup) ram() (RamInfo, bool) {
	limit := uint64(math.MaxUint64)
	for dir := range g.directories {
		if n, err := readUint(filepath.Join(dir, "memory.max")); err == nil {
			limit = min(limit, n)
		}
	}
	if limit == math.MaxUint64 {
		return RamInfo{}, false
	}
	used, err := readUint(filepath.Join(g.dir, "memory.current"))
	if err != nil {
		return RamInfo{}, false
	}
	return RamInfo{Total: limit, Used: used, Mode: "cgroup-v2"}, true
}

// The wire format has no unknown total. Use zero when no finite swap quota
// is visible, while preserving any measured usage.
func (g unifiedGroup) swap() RamInfo {
	result := RamInfo{Mode: "cgroup-v2"}
	if g.dir == "" {
		return result
	}
	limit := uint64(math.MaxUint64)
	for dir := range g.directories {
		if n, err := readUint(filepath.Join(dir, "memory.swap.max")); err == nil {
			limit = min(limit, n)
		}
	}
	if limit != math.MaxUint64 {
		result.Total = limit
	}
	result.Used, _ = readUint(filepath.Join(g.dir, "memory.swap.current"))
	return result
}
