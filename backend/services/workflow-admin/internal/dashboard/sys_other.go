//go:build !linux

package dashboard

import (
	"fmt"
	"runtime"
)

type CPUTimes struct {
	Idle  uint64
	Total uint64
}

var errUnsupported = fmt.Errorf("当前系统 %s 不提供 /proc 指标", runtime.GOOS)

func readCPUTimes() (CPUTimes, error)                  { return CPUTimes{}, errUnsupported }
func readMemPercent() (float64, uint64, uint64, error) { return 0, 0, 0, errUnsupported }
func readLoad1() (float64, error)                      { return 0, errUnsupported }
func readDisk(string) (uint64, uint64, uint64, error)  { return 0, 0, 0, errUnsupported }

const systemSource = "非 Linux 环境，系统指标不可用"
