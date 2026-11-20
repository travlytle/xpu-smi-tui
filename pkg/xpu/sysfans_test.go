package xpu

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSystemFansReadsBoardFansWithLabels(t *testing.T) {
	root := t.TempDir()
	write := func(path, v string) {
		t.Helper()
		p := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(v+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A Super I/O chip: fan1 on a firmware curve, fan2 driven by software,
	// fan3 hidden by config, fan4 an empty header.
	write("hwmon/hwmon2/name", "nct6795")
	write("hwmon/hwmon2/fan1_input", "384")
	write("hwmon/hwmon2/pwm1", "77")
	write("hwmon/hwmon2/pwm1_enable", "5")
	write("hwmon/hwmon2/fan2_input", "675")
	write("hwmon/hwmon2/pwm2", "82")
	write("hwmon/hwmon2/pwm2_enable", "1")
	write("hwmon/hwmon2/fan3_input", "700")
	write("hwmon/hwmon2/fan4_input", "0")
	// A GPU's own fan: shown per card, not here.
	write("hwmon/hwmon4/name", "xe")
	write("hwmon/hwmon4/fan1_input", "1100")
	write("sensors.d/board.conf", "chip \"nct6795-isa-*\"\n\tlabel fan1 \"CPU pump\"  # cooler\n    ignore fan3\n")

	hwmonRoot = filepath.Join(root, "hwmon")
	sensorsConfigs = []string{filepath.Join(root, "sensors.d/*")}
	defer func() { hwmonRoot, sensorsConfigs = "/sys/class/hwmon", []string{"/etc/sensors3.conf", "/etc/sensors.d/*"} }()

	sf := NewSystemFans()
	fans := sf.Read()
	if len(fans) != 2 {
		t.Fatalf("got %d fans, want 2: %+v", len(fans), fans)
	}
	if f := fans[0]; f.Label != "CPU pump" || f.RPM != 384 || f.Control != "auto" || int(f.DutyPct) != 30 {
		t.Errorf("fan1 = %+v", f)
	}
	if f := fans[1]; f.Label != "fan2" || f.Control != "manual" || f.Key != "nct6795/fan2" {
		t.Errorf("fan2 = %+v", f)
	}
	// A fan once seen stays listed when it stops, so a stalled fan shows 0.
	write("hwmon/hwmon2/fan2_input", "0")
	if fans = sf.Read(); len(fans) != 2 || fans[1].RPM != 0 {
		t.Errorf("stopped fan dropped: %+v", fans)
	}
}
