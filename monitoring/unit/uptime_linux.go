//go:build linux

package monitoring

import (
	"fmt"
	"github.com/shirou/gopsutil/v4/cpu"
	"golang.org/x/sys/unix"
	"os"
	"strconv"
	"strings"
)

var procUptimePath = "/proc/uptime"

// procUptime 读取 /proc/uptime 的第一个字段（秒）。
// 普通机器上它与 sysinfo(2) 的结果一致；在 LXC 容器里它是容器自己的运行时间。
// 监控宿主机（设置了 HOST_PROC）时保持原行为，读不到或格式不对时返回 false，由调用方回退。
func procUptime() (uint64, bool) {
	if flags.HostProc != "" {
		return 0, false
	}
	b, err := os.ReadFile(procUptimePath)
	if err != nil {
		return 0, false
	}
	fields := strings.Fields(string(b))
	if len(fields) == 0 {
		return 0, false
	}
	secs, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || secs < 0 {
		return 0, false
	}
	return uint64(secs), true
}

// In a private PID namespace, PID 1 starts with the container. CLOCK_BOOTTIME
// uses the same boot-time clock as field 22 of /proc/1/stat.
func Uptime() (uint64, error) {
	if os.Getenv("AGENT_CONTAINER_METRICS") != "1" {
		return systemUptime()
	}
	raw, err := os.ReadFile("/proc/1/stat")
	if err != nil {
		return 0, err
	}
	var now unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_BOOTTIME, &now); err != nil {
		return 0, err
	}
	return pidAge(string(raw), float64(now.Sec)+float64(now.Nsec)/1e9, cpu.ClocksPerSec)
}

func pidAge(stat string, now, hz float64) (uint64, error) {
	// The parenthesized command name may contain spaces or closing parentheses.
	end := strings.LastIndexByte(stat, ')')
	fields := strings.Fields(stat[end+1:])
	if end < 0 || len(fields) < 20 || hz <= 0 {
		return 0, fmt.Errorf("invalid PID 1 stat or clock frequency")
	}
	ticks, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return 0, err
	}
	age := now - float64(ticks)/hz
	if age < 0 {
		return 0, fmt.Errorf("PID 1 start time exceeds boot clock")
	}
	return uint64(age), nil
}
