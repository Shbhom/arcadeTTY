//go:build linux

package resources

import (
	"fmt"
	"strconv"
	"strings"
)

const cpuPeriodMicros int64 = 100000

func verifyAggregateLimits(root string, limits Limits) error {
	if err := limits.Validate(); err != nil {
		return err
	}

	cpuMax, err := readCgroupFile(root, "cpu.max")
	if err != nil {
		return err
	}

	fields := strings.Fields(cpuMax)

	if len(fields) != 2 {
		return fmt.Errorf("invalid cpu.max: %q", cpuMax)
	}

	quota, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil || quota <= 0 {
		return fmt.Errorf("invalid CPU quota: %q", fields[0])
	}

	period, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || period <= 0 {
		return fmt.Errorf("invalid CPU period: %q", fields[1])
	}

	actualPercent := float64(quota) / float64(period) * 100

	if actualPercent != float64(limits.CPUQuotaPercent) {
		return fmt.Errorf(
			"unexpected aggregate CPU quota: got %g%%, want %d%%",
			actualPercent,
			limits.CPUQuotaPercent,
		)
	}

	expected := []struct {
		name  string
		value int64
	}{
		{"memory.high", limits.MemoryHighBytes},
		{"memory.max", limits.MemoryMaxBytes},
		{"memory.swap.max", limits.SwapMaxBytes},
		{"pids.max", limits.TasksMax},
	}

	for _, entry := range expected {
		actual, err := readCgroupFile(root, entry.name)
		if err != nil {
			return err
		}

		want := strconv.FormatInt(entry.value, 10)

		if actual != want {
			return fmt.Errorf(
				"unexpected aggregate %s: got %q, want %q",
				entry.name,
				actual,
				want,
			)
		}
	}

	return nil
}

func applyGameLimits(dir string, limits Limits) error {
	if err := limits.Validate(); err != nil {
		return fmt.Errorf("invalid game limits: %w", err)
	}

	const maxInt64 = int64(1<<63 - 1)

	if limits.CPUQuotaPercent > maxInt64/(cpuPeriodMicros/100) {
		return fmt.Errorf("CPU quota exceeds supported range")
	}

	quota := limits.CPUQuotaPercent * (cpuPeriodMicros / 100)

	settings := []struct {
		name  string
		value string
	}{
		{
			"cpu.max",
			fmt.Sprintf("%d %d", quota, cpuPeriodMicros),
		},
		{
			"memory.high",
			strconv.FormatInt(limits.MemoryHighBytes, 10),
		},
		{
			"memory.max",
			strconv.FormatInt(limits.MemoryMaxBytes, 10),
		},
		{
			"memory.swap.max",
			strconv.FormatInt(limits.SwapMaxBytes, 10),
		},
		{
			"pids.max",
			strconv.FormatInt(limits.TasksMax, 10),
		},
		{
			"memory.oom.group",
			"1",
		},
	}

	for _, setting := range settings {
		if err := writeCgroupFile(
			dir,
			setting.name,
			setting.value,
		); err != nil {
			return err
		}
	}

	return nil
}
