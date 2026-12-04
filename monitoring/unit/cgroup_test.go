package monitoring

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestContainerSample(t *testing.T) {
	root := t.TempDir()
	leaf := filepath.Join(root, "leaf")
	if err := os.Mkdir(leaf, 0700); err != nil {
		t.Fatal(err)
	}
	for path, value := range map[string]string{"cpu.max": "25000 100000", "leaf/cpu.max": "max 100000", "memory.max": "617349120", "leaf/memory.max": "max", "leaf/memory.current": "12345"} {
		if err := os.WriteFile(filepath.Join(root, path), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	group := locateGroup("0::/slice/leaf", "1 2 0:1 /slice "+root+" rw - cgroup2 cgroup rw")
	quota := group.cpuQuota()
	if quota != 0.25 {
		t.Fatal(quota)
	}
	cpu := staticCPU(quota)
	if cpu.CPUName != "Container CPU quota: 0.25 vCPU" || cpu.CPUCores != 1 {
		t.Fatal(cpu)
	}
	mem, ok := group.ram()
	if !ok || mem.Total != 617349120 || mem.Used != 12345 {
		t.Fatal(mem)
	}
	var sample cpuSample
	now := time.Now()
	if sample.percent(now, 300000, quota) != 0 || sample.percent(now.Add(time.Second), 425000, quota) != 50 {
		t.Fatal("expected half of quota")
	}
}

func TestSwapQuota(t *testing.T) {
	dir := t.TempDir()
	g := unifiedGroup{dir, dir}
	for _, tt := range []struct {
		max   string
		total uint64
	}{{"0", 0}, {"max", 0}, {"8192", 8192}} {
		if err := os.WriteFile(filepath.Join(dir, "memory.swap.max"), []byte(tt.max), 0600); err != nil {
			t.Fatal(err)
		}
		if got := g.swap(); got.Total != tt.total {
			t.Fatal(got)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "memory.swap.current"), []byte("4096"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := g.swap(); got.Used != 4096 {
		t.Fatal(got)
	}
}
