//go:build linux

package dashboard

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// CPUTimes 来自 /proc/stat 第一行的累计 jiffies。
type CPUTimes struct {
	Idle  uint64
	Total uint64
}

func readCPUTimes() (CPUTimes, error) {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return CPUTimes{}, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "cpu ") {
			continue
		}
		fields := strings.Fields(line)[1:]
		var t CPUTimes
		for i, fld := range fields {
			v, err := strconv.ParseUint(fld, 10, 64)
			if err != nil {
				return CPUTimes{}, err
			}
			// guest / guest_nice 已计入 user / nice，避免重复累加
			if i >= 8 {
				break
			}
			t.Total += v
			if i == 3 || i == 4 { // idle + iowait
				t.Idle += v
			}
		}
		return t, nil
	}
	return CPUTimes{}, fmt.Errorf("/proc/stat 中没有 cpu 汇总行")
}

func readMemPercent() (float64, uint64, uint64, error) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0, 0, err
	}
	defer f.Close()
	var total, avail, free, buffers, cached uint64
	haveAvail := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		v, _ := strconv.ParseUint(fields[1], 10, 64)
		switch fields[0] {
		case "MemTotal:":
			total = v
		case "MemAvailable:":
			avail, haveAvail = v, true
		case "MemFree:":
			free = v
		case "Buffers:":
			buffers = v
		case "Cached:":
			cached = v
		}
	}
	if total == 0 {
		return 0, 0, 0, fmt.Errorf("/proc/meminfo 缺少 MemTotal")
	}
	if !haveAvail {
		avail = free + buffers + cached
	}
	if avail > total {
		avail = total
	}
	used := total - avail
	return float64(used) / float64(total) * 100, used * 1024, total * 1024, nil
}

func readLoad1() (float64, error) {
	b, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0, err
	}
	fields := strings.Fields(string(b))
	if len(fields) == 0 {
		return 0, fmt.Errorf("/proc/loadavg 为空")
	}
	return strconv.ParseFloat(fields[0], 64)
}

func readDisk(path string) (total, used, free uint64, err error) {
	var st syscall.Statfs_t
	if err = syscall.Statfs(path, &st); err != nil {
		return 0, 0, 0, err
	}
	bs := uint64(st.Bsize)
	total = st.Blocks * bs
	free = st.Bavail * bs
	used = (st.Blocks - st.Bfree) * bs
	return total, used, free, nil
}

const systemSource = "workflow-admin 容器所在 Linux 内核：/proc/stat、/proc/meminfo、/proc/loadavg、statfs(/)"
