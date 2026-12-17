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

func TestParseLS(t *testing.T) {
	metrics := parseLS(testLSOutput)
	if len(metrics) != 8 {
		t.Fatalf("expected 8 metrics, got %d", len(metrics))
	}

	// First device (chip_id=1): ports 0x4 up, 0x5 up, 0x6 down, 0x7 down
	expect := []struct {
		chip  string
		die   string
		port  string
		value float64
	}{
		{"1", "1", "0x4", 1.0},
		{"1", "1", "0x5", 1.0},
		{"1", "1", "0x6", 0.0},
		{"1", "1", "0x7", 0.0},
		// Second device (chip_id=0)
		{"0", "1", "0x4", 1.0},
		{"0", "1", "0x5", 1.0},
		{"0", "1", "0x6", 0.0},
		{"0", "1", "0x7", 0.0},
	}

	for i, e := range expect {
		m := metrics[i]
		if m.Name != "ub_link_status" {
			t.Errorf("[%d] name = %q, want ub_link_status", i, m.Name)
		}
		if m.Component != "ub" {
			t.Errorf("[%d] component = %q, want ub", i, m.Component)
		}
		if m.Value != e.value {
			t.Errorf("[%d] value = %v, want %v", i, m.Value, e.value)
		}
		if m.Labels["chip_id"] != e.chip {
			t.Errorf("[%d] chip_id = %q, want %q", i, m.Labels["chip_id"], e.chip)
		}
		if m.Labels["die_id"] != e.die {
			t.Errorf("[%d] die_id = %q, want %q", i, m.Labels["die_id"], e.die)
		}
		if m.Labels["port_id"] != e.port {
			t.Errorf("[%d] port_id = %q, want %q", i, m.Labels["port_id"], e.port)
		}
	}
}

func TestParseLSEmpty(t *testing.T) {
	metrics := parseLS("")
	if len(metrics) != 0 {
		t.Errorf("expected 0 metrics from empty input, got %d", len(metrics))
	}
}

func TestParseLSMissingPortContext(t *testing.T) {
	// link_status without a preceding port_id should be skipped
	input := "link_status: up\n"
	metrics := parseLS(input)
	if len(metrics) != 0 {
		t.Errorf("expected 0 metrics, got %d", len(metrics))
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
