// Package ub collects Unified Bus (UB) interconnect metrics via the ubctl
// command-line tool. UB is Huawei's high-speed interconnect used in Kunpeng
// supernode chassis to pool memory across multiple compute nodes.
package ub

import (
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Computing-Availability-Tools/CATMonitor/internal/collector"
)

// ubPort identifies one UB port on one die of one chip.
type ubPort struct {
	ChipID string
	DieID  string
	PortID string
}

// UBCollector gathers UB metrics by executing ubctl commands. When the tool
// or its kernel modules are absent the collector returns no metrics (graceful
// degradation on non-UB hardware).
type UBCollector struct {
	interval time.Duration
	// staticOnce ensures static info (fw version, port config) is collected
	// only on the first Collect() call, then cached.
	staticOnce    sync.Once
	staticMetrics []collector.Metric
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

// pktStatsFields maps the ubctl pkt_stats output fields we track to their
// CATMonitor metric names. Only these are extracted from the 200+ line output.
var pktStatsFields = map[string]string{
	"crc_error_sum":             "ub_crc_errors",
	"retry_req_sum":             "ub_retry_requests",
	"retry_ack_sum":             "ub_retry_acks",
	"phy_reinit_cnt":            "ub_phy_reinit_count",
	"pfa_dfx_rx_err_pkt_in_cnt": "ub_rx_err_packets",
	"tx_busi_pkt_num":           "ub_tx_packets",
	"rx_busi_pkt_num":           "ub_rx_packets",
	"tx_ctrl_pkt_num":           "ub_tx_ctrl_packets",
	"rx_ctrl_pkt_num":           "ub_rx_ctrl_packets",
}

// Collect executes ubctl commands to gather all UB metrics:
//  1. ubctl ls → discover devices/ports + link status
//  2. per port: ubctl -c C -d D -m dl -p P -f pkt_stats → 9 error/throughput metrics
//  3. per port: ubctl -c C -d D -m dl -p P -f link_status → link width
func (c *UBCollector) Collect() ([]collector.Metric, error) {
	out, err := exec.Command("ubctl", "ls").Output()
	if err != nil {
		// ubctl not installed or /dev/fwctl missing: return empty (not an
		// error — the daemon continues with other collectors).
		return nil, nil
	}

	// Discover devices and collect link_status metrics from ls output.
	linkMetrics, ports := parseLS(string(out))
	if len(ports) == 0 {
		return linkMetrics, nil
	}

	// Query per-port metrics concurrently (ubctl subprocess calls are the
	// bottleneck: 2 devices × 4 ports × 2 commands = 16 calls).
	var mu sync.Mutex
	var all []collector.Metric = linkMetrics
	var wg sync.WaitGroup

	for _, p := range ports {
		wg.Add(2)
		go func(p ubPort) {
			defer wg.Done()
			metrics := c.collectPktStats(p)
			mu.Lock()
			all = append(all, metrics...)
			mu.Unlock()
		}(p)
		go func(p ubPort) {
			defer wg.Done()
			metrics := c.collectLinkWidth(p)
			mu.Lock()
			all = append(all, metrics...)
			mu.Unlock()
		}(p)
	}
	wg.Wait()

	// Static info (fw version, port config): collected once on the first
	// call, then cached and re-emitted on every cycle.
	c.staticOnce.Do(func() {
		c.staticMetrics = c.collectStaticInfo(ports)
	})
	all = append(all, c.staticMetrics...)

	// Sort for deterministic output: concurrent goroutines complete in
	// varying order, so the metrics slice would be non-deterministic without
	// this. Sort by metric name, then by the port label (chip+port).
	sort.Slice(all, func(i, j int) bool {
		if all[i].Name != all[j].Name {
			return all[i].Name < all[j].Name
		}
		return all[i].Labels["port"] < all[j].Labels["port"]
	})

	return all, nil
}

// collectStaticInfo gathers firmware version and port configuration.
// These are string values stored as metric labels (Value=1 means "present").
func (c *UBCollector) collectStaticInfo(ports []ubPort) []collector.Metric {
	var metrics []collector.Metric

	// Firmware version: once per unique (chip_id, die_id).
	type deviceKey struct{ chip, die string }
	seen := map[deviceKey]bool{}
	for _, p := range ports {
		key := deviceKey{p.ChipID, p.DieID}
		if seen[key] {
			continue // already queried this device
		}
		seen[key] = true

		out, err := exec.Command("ubctl", "-c", p.ChipID, "-d", p.DieID, "-m", "fw_version").Output()
		if err != nil {
			continue
		}
		// Output: "firmware version: B0600_1704"
		fw := ""
		for _, line := range strings.Split(string(out), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "firmware version:") {
				fw = strings.TrimSpace(strings.TrimPrefix(line, "firmware version:"))
				break
			}
		}
		if fw != "" {
			metrics = append(metrics, collector.Metric{
				Name:  "ub_fw_version",
				Value: 1,
				Labels: map[string]string{
					"chip_id": p.ChipID,
					"die_id":  p.DieID,
					"version": fw,
				},
				Component: "ub",
			})
		}
	}

	// Port config: once per port (target_speed, speed_ability, lane_num, fec).
	for _, p := range ports {
		out, err := exec.Command("ubctl", "-c", p.ChipID, "-d", p.DieID, "-m", "port_info", "-p", p.PortID).Output()
		if err != nil {
			continue
		}
		labels := map[string]string{
			"chip_id": p.ChipID,
			"die_id":  p.DieID,
			"port_id": p.PortID,
		}
		for _, line := range strings.Split(string(out), "\n") {
			line = strings.TrimSpace(line)
			for _, field := range []string{"target_speed", "speed_ability", "lane_num", "fec"} {
				prefix := field + ":"
				if strings.HasPrefix(line, prefix) {
					labels[field] = strings.TrimSpace(strings.TrimPrefix(line, prefix))
					break
				}
			}
		}
		// Only emit if we found at least the target_speed (indicating valid port_info).
		if _, ok := labels["target_speed"]; ok {
			metrics = append(metrics, collector.Metric{
				Name:      "ub_port_config",
				Value:     1,
				Labels:    labels,
				Component: "ub",
			})
		}
	}
	return metrics
}

// collectPktStats runs "ubctl -c C -d D -m dl -p P -f pkt_stats" and extracts
// the tracked fields (see pktStatsFields).
func (c *UBCollector) collectPktStats(p ubPort) []collector.Metric {
	out, err := exec.Command("ubctl", "-c", p.ChipID, "-d", p.DieID, "-m", "dl", "-p", p.PortID, "-f", "pkt_stats").Output()
	if err != nil {
		return nil
	}
	return parsePktStats(string(out), p)
}

// collectLinkWidth runs "ubctl -c C -d D -m dl -p P -f link_status" and extracts
// the current link width.
func (c *UBCollector) collectLinkWidth(p ubPort) []collector.Metric {
	out, err := exec.Command("ubctl", "-c", p.ChipID, "-d", p.DieID, "-m", "dl", "-p", p.PortID, "-f", "link_status").Output()
	if err != nil {
		return nil
	}
	return parseLinkWidth(string(out), p)
}

// parseLS extracts one ub_link_status metric per port from the ubctl ls
// output, and returns the discovered ports for subsequent per-port queries.
func parseLS(text string) ([]collector.Metric, []ubPort) {
	var metrics []collector.Metric
	var ports []ubPort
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
			if portID == "" || chipID == "" || dieID == "" {
				continue
			}
			p := ubPort{ChipID: chipID, DieID: dieID, PortID: portID}
			ports = append(ports, p)
			metrics = append(metrics, newMetric("ub_link_status", linkStatusValue(status), p))
		}
	}
	return metrics, ports
}

// parsePktStats extracts the tracked fields from the pkt_stats output.
// Values are hex (0x...) and are parsed with strconv.ParseUint(s, 0, 64).
func parsePktStats(text string, p ubPort) []collector.Metric {
	var metrics []collector.Metric
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		idx := strings.Index(line, ": ")
		if idx < 0 {
			continue
		}
		key := line[:idx]
		valStr := strings.TrimSpace(line[idx+2:])

		metricName, tracked := pktStatsFields[key]
		if !tracked {
			continue
		}
		// Parse hex (0x...) or decimal value.
		val, err := strconv.ParseUint(valStr, 0, 64)
		if err != nil {
			continue // malformed line, skip
		}
		metrics = append(metrics, newMetric(metricName, float64(val), p))
	}
	return metrics
}

// parseLinkWidth extracts cur_rx_link_wid from the link_status output.
func parseLinkWidth(text string, p ubPort) []collector.Metric {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "cur_rx_link_wid:") {
			valStr := strings.TrimSpace(strings.TrimPrefix(line, "cur_rx_link_wid:"))
			val, err := strconv.ParseUint(valStr, 0, 64)
			if err != nil {
				return nil
			}
			return []collector.Metric{newMetric("ub_link_width", float64(val), p)}
		}
	}
	return nil
}

// newMetric builds a UB metric with standard labels. The "port" label is a
// combined chip+port identifier used by the tracked-series split — it must be
// unique across devices because different chips can share the same port_id.
func newMetric(name string, value float64, p ubPort) collector.Metric {
	return collector.Metric{
		Name:  name,
		Value: value,
		Labels: map[string]string{
			"chip_id": p.ChipID,
			"die_id":  p.DieID,
			"port_id": p.PortID,
			// Combined device identifier for the history ring split: "c1_0x4"
			// = chip 1, port 0x4. The UI parses this for display.
			"port": fmt.Sprintf("c%s_%s", p.ChipID, p.PortID),
		},
		Component: "ub",
	}
}

// linkStatusValue maps "up"/"down" to 1.0/0.0.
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

// formatPortLabel returns a human-readable port label (used in logging).
func formatPortLabel(p ubPort) string {
	return fmt.Sprintf("chip=%s die=%s port=%s", p.ChipID, p.DieID, p.PortID)
}
