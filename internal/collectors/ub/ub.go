// Package ub collects Unified Bus (UB) interconnect metrics via the ubctl
// command-line tool. UB is Huawei's high-speed interconnect used in Kunpeng
// supernode chassis to pool memory across multiple compute nodes.
package ub

import (
	"os/exec"
	"strings"
	"time"

	"github.com/Computing-Availability-Tools/CATMonitor/internal/collector"
)

// UBCollector gathers UB link status by executing "ubctl ls" and parsing
// its output. When the tool or its kernel modules are absent the collector
// returns no metrics (graceful degradation on non-UB hardware).
type UBCollector struct {
	interval time.Duration
}

// New creates a UBCollector.
func New() *UBCollector {
	return &UBCollector{interval: 5 * time.Second}
}

// Name implements collector.Collector.
func (c *UBCollector) Name() string { return "ub" }

// Component implements collector.Collector.
func (c *UBCollector) Component() string { return "ub" }

// Priority implements collector.Collector.
func (c *UBCollector) Priority() collector.Priority { return collector.PriorityHigh }

// DefaultInterval implements collector.Collector.
func (c *UBCollector) DefaultInterval() time.Duration { return c.interval }

// DefaultEnabled implements collector.Collector.
func (c *UBCollector) DefaultEnabled() bool { return true }

// Collect executes ubctl ls and parses the per-port link status.
// Output format (from real hardware):
//
//	ubctl_id: 0
//		chip_id: 1
//		die_id: 1
//		port_count: 4
//			port_id: 0x4
//			port_type: ub
//			link_status: up
//			port_id: 0x5
//			port_type: ub
//			link_status: down
//	...
//	total ubctl count: 2
func (c *UBCollector) Collect() ([]collector.Metric, error) {
	out, err := exec.Command("ubctl", "ls").Output()
	if err != nil {
		// ubctl not installed or /dev/fwctl missing: return empty (not an
		// error — the daemon continues with other collectors).
		return nil, nil
	}
	return parseLS(string(out)), nil
}

// parseLS extracts one ub_link_status metric per port from the ubctl ls
// output. The parser is line-oriented and stateful: chip_id/die_id persist
// across ports until the next device header.
func parseLS(text string) []collector.Metric {
	var metrics []collector.Metric
	chipID := ""
	dieID := ""
	portID := ""

	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		switch {
		case strings.HasPrefix(line, "chip_id:"):
			chipID = strings.TrimSpace(strings.TrimPrefix(line, "chip_id:"))
		case strings.HasPrefix(line, "die_id:"):
			dieID = strings.TrimSpace(strings.TrimPrefix(line, "die_id:"))
		case strings.HasPrefix(line, "port_id:"):
			portID = strings.TrimSpace(strings.TrimPrefix(line, "port_id:"))
		case strings.HasPrefix(line, "link_status:"):
			status := strings.TrimSpace(strings.TrimPrefix(line, "link_status:"))
			if portID == "" {
				continue // no port context yet (shouldn't happen)
			}
			value := 0.0
			if status == "up" {
				value = 1.0
			}
			metrics = append(metrics, collector.Metric{
				Name:  "ub_link_status",
				Value: value,
				Labels: map[string]string{
					"chip_id": chipID,
					"die_id":  dieID,
					"port_id": portID,
				},
				Component: "ub",
			})
		}
	}
	return metrics
}

// linkStatusValue is used by tests to verify the up/down mapping.
func linkStatusValue(status string) float64 {
	if status == "up" {
		return 1.0
	}
	return 0.0
}

// init registers the UB collector with the default registry (side-effect
// import in cmd/catmonitor/main.go).
func init() {
	collector.DefaultRegistry.Register(New())
}
