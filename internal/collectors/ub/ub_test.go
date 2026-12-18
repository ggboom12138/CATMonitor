package ub

import (
	"testing"
)

// Real output from a Kunpeng supernode test environment (2026-12-17).
const testLSOutput = `ubctl_id: 0
	chip_id: 1
	die_id: 1
	port_count: 4
		port_id: 0x4
		port_type: ub
		link_status: up
		port_id: 0x5
		port_type: ub
		link_status: up
		port_id: 0x6
		port_type: ub
		link_status: down
		port_id: 0x7
		port_type: ub
		link_status: down
ubctl_id: 1
	chip_id: 0
	die_id: 1
	port_count: 4
		port_id: 0x4
		port_type: ub
		link_status: up
		port_id: 0x5
		port_type: ub
		link_status: up
		port_id: 0x6
		port_type: ub
		link_status: down
		port_id: 0x7
		port_type: ub
		link_status: down

total ubctl count: 2
`

// Truncated pkt_stats output — only the fields we track plus some noise.
const testPktStats = `-------------------------- dl-pkt_stats --------------------------
port_id: 0x4
tx_vl0_pkt_num: 0x106b
tx_vl1_pkt_num: 0x346316150
crc_error_sum: 0x16457
retry_req_sum: 0x84
retry_ack_sum: 0x2
phy_reinit_cnt: 0x82
tx_busi_pkt_num: 0x36f6c11f6
rx_busi_pkt_num: 0x36f6c2063
tx_ctrl_pkt_num: 0x52f3e1eef
rx_ctrl_pkt_num: 0x1adc311bb7
pfa_dfx_rx_err_pkt_in_cnt: 0x0
some_untracked_field: 0xdead
`

const testLinkStatus = `-------------------------- dl-link_status --------------------------
port_id: 0x4
link_state: 0x1
cur_port_type: 0x1
lstm_state: 0xa
cur_rx_link_wid: 0x4
cur_tx_link_wid: 0x4
cur_link_speed: 0x8
`

func TestParseLS(t *testing.T) {
	metrics, ports := parseLS(testLSOutput)
	if len(metrics) != 8 {
		t.Fatalf("expected 8 link_status metrics, got %d", len(metrics))
	}
	if len(ports) != 8 {
		t.Fatalf("expected 8 ports discovered, got %d", len(ports))
	}

	// First device (chip_id=1): ports 0x4 up, 0x5 up, 0x6 down, 0x7 down
	expect := []struct {
		chip  string
		port  string
		value float64
	}{
		{"1", "0x4", 1.0},
		{"1", "0x5", 1.0},
		{"1", "0x6", 0.0},
		{"1", "0x7", 0.0},
		{"0", "0x4", 1.0},
		{"0", "0x5", 1.0},
		{"0", "0x6", 0.0},
		{"0", "0x7", 0.0},
	}
	for i, e := range expect {
		m := metrics[i]
		if m.Name != "ub_link_status" {
			t.Errorf("[%d] name = %q", i, m.Name)
		}
		if m.Value != e.value {
			t.Errorf("[%d] value = %v, want %v", i, m.Value, e.value)
		}
		if m.Labels["chip_id"] != e.chip {
			t.Errorf("[%d] chip_id = %q, want %q", i, m.Labels["chip_id"], e.chip)
		}
		if m.Labels["port_id"] != e.port {
			t.Errorf("[%d] port_id = %q, want %q", i, m.Labels["port_id"], e.port)
		}
	}
}

func TestParsePktStats(t *testing.T) {
	p := ubPort{ChipID: "1", DieID: "1", PortID: "0x4"}
	metrics := parsePktStats(testPktStats, p)

	// 9 tracked fields
	if len(metrics) != 9 {
		t.Fatalf("expected 9 metrics, got %d", len(metrics))
	}

	// Verify each metric name and value.
	expected := map[string]float64{
		"ub_crc_errors":       0x16457,     // 91223
		"ub_retry_requests":   0x84,        // 132
		"ub_retry_acks":       0x2,         // 2
		"ub_phy_reinit_count": 0x82,        // 130
		"ub_rx_err_packets":   0x0,         // 0
		"ub_tx_packets":       0x36f6c11f6, // large
		"ub_rx_packets":       0x36f6c2063,
		"ub_tx_ctrl_packets":  0x52f3e1eef,
		"ub_rx_ctrl_packets":  0x1adc311bb7,
	}
	for _, m := range metrics {
		want, ok := expected[m.Name]
		if !ok {
			t.Errorf("unexpected metric %q", m.Name)
			continue
		}
		if m.Value != want {
			t.Errorf("%s: value = %v (want %v / hex 0x%x)", m.Name, m.Value, want, want)
		}
	}
}

func TestParseLinkWidth(t *testing.T) {
	p := ubPort{ChipID: "0", DieID: "1", PortID: "0x4"}
	metrics := parseLinkWidth(testLinkStatus, p)
	if len(metrics) != 1 {
		t.Fatalf("expected 1 metric, got %d", len(metrics))
	}
	if metrics[0].Name != "ub_link_width" {
		t.Errorf("name = %q, want ub_link_width", metrics[0].Name)
	}
	if metrics[0].Value != 4.0 {
		t.Errorf("value = %v, want 4.0 (X4)", metrics[0].Value)
	}
}

func TestParseLSEmpty(t *testing.T) {
	metrics, ports := parseLS("")
	if len(metrics) != 0 || len(ports) != 0 {
		t.Errorf("expected empty from empty input, got %d metrics, %d ports", len(metrics), len(ports))
	}
}

func TestParseLSMissingPortContext(t *testing.T) {
	// link_status without a preceding port_id should be skipped
	metrics, _ := parseLS("link_status: up\n")
	if len(metrics) != 0 {
		t.Errorf("expected 0 metrics, got %d", len(metrics))
	}
}

func TestParsePktStatsUntracked(t *testing.T) {
	p := ubPort{ChipID: "0", DieID: "1", PortID: "0x4"}
	metrics := parsePktStats("some_untracked_field: 0xdead\n", p)
	if len(metrics) != 0 {
		t.Errorf("expected 0 metrics from untracked field, got %d", len(metrics))
	}
}

func TestParsePktStatsMalformed(t *testing.T) {
	p := ubPort{ChipID: "0", DieID: "1", PortID: "0x4"}
	// A tracked field with a non-hex value should be skipped
	metrics := parsePktStats("crc_error_sum: not_hex\n", p)
	if len(metrics) != 0 {
		t.Errorf("expected 0 metrics from malformed value, got %d", len(metrics))
	}
}

func TestLinkStatusValue(t *testing.T) {
	if linkStatusValue("up") != 1.0 {
		t.Error("up should map to 1.0")
	}
	if linkStatusValue("down") != 0.0 {
		t.Error("down should map to 0.0")
	}
}

func TestNewMetricLabels(t *testing.T) {
	p := ubPort{ChipID: "1", DieID: "1", PortID: "0x4"}
	m := newMetric("ub_test", 42.0, p)
	if m.Labels["chip_id"] != "1" || m.Labels["die_id"] != "1" || m.Labels["port_id"] != "0x4" {
		t.Errorf("labels = %v", m.Labels)
	}
	if m.Component != "ub" {
		t.Errorf("component = %q, want ub", m.Component)
	}
}
