package xpu

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// SystemFan is one motherboard (or other non-GPU) fan from hwmon.
type SystemFan struct {
	Key     string  // stable id: chip name + sensor, e.g. "nct6795/fan1"
	Label   string  // the chip's own label, then lm-sensors config, else the sensor name
	RPM     float64 //
	DutyPct float64 // -1 when the header has no pwm control
	Control string  // "auto" (firmware curve), "manual" (software sets the duty), "full", or ""
}

// gpuHwmon are hwmon drivers that belong to graphics cards; their fans are
// shown per card already.
var gpuHwmon = map[string]bool{"xe": true, "i915": true, "amdgpu": true, "radeon": true, "nouveau": true}

const defaultHwmonRoot = "/sys/class/hwmon"

var defaultSensorsConfigs = []string{"/etc/sensors3.conf", "/etc/sensors.d/*"}

// SystemFans reads every non-GPU fan that hwmon reports. A header with
// nothing plugged in reads 0 rpm and no pwm; it is left out. Labels come from
// the chip when it has them (few do), then from lm-sensors' config ("label
// fan1 ..."), so names set up for `sensors` carry over.
type SystemFans struct {
	hwmonRoot string
	labels    map[string]map[string]string // chip prefix -> sensor -> label
	seen      map[string]bool              // fans shown once stay, even at 0 rpm
}

// NewSystemFans loads the lm-sensors labels once.
func NewSystemFans() *SystemFans {
	return newSystemFans(defaultHwmonRoot, defaultSensorsConfigs)
}

func newSystemFans(hwmonRoot string, configs []string) *SystemFans {
	return &SystemFans{
		hwmonRoot: hwmonRoot,
		labels:    loadSensorsLabels(configs),
		seen:      map[string]bool{},
	}
}

var fanInput = regexp.MustCompile(`^fan(\d+)_input$`)

// Read returns the fans in a stable order: by chip, then sensor number.
func (s *SystemFans) Read() []SystemFan {
	dirs, _ := filepath.Glob(filepath.Join(s.hwmonRoot, "hwmon*"))
	sort.Slice(dirs, func(i, j int) bool { return chipName(dirs[i]) < chipName(dirs[j]) })
	var fans []SystemFan
	for _, dir := range dirs {
		chip := chipName(dir)
		if chip == "" || gpuHwmon[chip] {
			continue
		}
		entries, _ := os.ReadDir(dir)
		var nums []int
		for _, e := range entries {
			if m := fanInput.FindStringSubmatch(e.Name()); m != nil {
				n, _ := strconv.Atoi(m[1])
				nums = append(nums, n)
			}
		}
		sort.Ints(nums)
		for _, n := range nums {
			sensor := "fan" + strconv.Itoa(n)
			rpm, ok := readFloat(filepath.Join(dir, sensor+"_input"))
			if !ok {
				continue
			}
			key := chip + "/" + sensor
			f := SystemFan{Key: key, RPM: rpm, DutyPct: -1, Label: sensor}
			// hwmon pairs pwmN with fanN on the common Super I/O chips.
			if pwm, ok := readFloat(filepath.Join(dir, "pwm"+strconv.Itoa(n))); ok {
				f.DutyPct = pwm / 255 * 100
				if mode, ok := readFloat(filepath.Join(dir, "pwm"+strconv.Itoa(n)+"_enable")); ok {
					f.Control = controlName(int(mode))
				}
			}
			if rpm <= 0 && !s.seen[key] {
				continue // nothing connected
			}
			s.seen[key] = true
			if l := readString(filepath.Join(dir, sensor+"_label")); l != "" {
				f.Label = l
			}
			switch l := s.label(chip, sensor); l {
			case ignored:
				continue
			case "":
			default:
				f.Label = l
			}
			fans = append(fans, f)
		}
	}
	return fans
}

// controlName follows the hwmon ABI for pwmN_enable: 0 no control (full
// speed), 1 manual, 2 and up an automatic mode run by the chip.
func controlName(mode int) string {
	switch {
	case mode == 0:
		return "full"
	case mode == 1:
		return "manual"
	case mode >= 2:
		return "auto"
	}
	return ""
}

func (s *SystemFans) label(chip, sensor string) string {
	if l := s.labels[chip][sensor]; l != "" {
		return l
	}
	return s.labels["*"][sensor]
}

func chipName(dir string) string { return readString(filepath.Join(dir, "name")) }

func readString(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func readFloat(path string) (float64, bool) {
	v, err := strconv.ParseFloat(readString(path), 64)
	return v, err == nil
}

// loadSensorsLabels reads the "chip", "label fanN" and "ignore fanN" statements of
// lm-sensors config files; everything else in them is ignored. A chip
// pattern such as "nct6795-isa-*" is matched on its prefix, the driver name.
func loadSensorsLabels(globs []string) map[string]map[string]string {
	labels := map[string]map[string]string{}
	for _, g := range globs {
		paths, _ := filepath.Glob(g)
		for _, p := range paths {
			f, err := os.Open(p)
			if err != nil {
				continue
			}
			var chips []string
			sc := bufio.NewScanner(f)
			for sc.Scan() {
				line, _, _ := strings.Cut(sc.Text(), "#")
				fields := sensorsFields(line)
				if len(fields) == 0 {
					continue
				}
				switch fields[0] {
				case "chip":
					chips = chips[:0]
					for _, c := range fields[1:] {
						prefix, _, _ := strings.Cut(c, "-")
						chips = append(chips, prefix)
					}
				case "ignore":
					if len(fields) < 2 || !strings.HasPrefix(fields[1], "fan") {
						continue
					}
					for _, c := range chips {
						if labels[c] == nil {
							labels[c] = map[string]string{}
						}
						labels[c][fields[1]] = ignored
					}
				case "label":
					if len(fields) < 3 || !strings.HasPrefix(fields[1], "fan") {
						continue
					}
					for _, c := range chips {
						if labels[c] == nil {
							labels[c] = map[string]string{}
						}
						labels[c][fields[1]] = fields[2]
					}
				}
			}
			f.Close()
		}
	}
	return labels
}

// ignored marks a fan an lm-sensors "ignore" statement hides.
const ignored = "\x00ignore"

// sensorsFields splits a config line on spaces, keeping "quoted strings" whole.
func sensorsFields(line string) []string {
	var out []string
	line = strings.ReplaceAll(line, "\t", " ")
	for line = strings.TrimSpace(line); line != ""; line = strings.TrimSpace(line) {
		if line[0] == '"' {
			end := strings.IndexByte(line[1:], '"')
			if end < 0 {
				out = append(out, line[1:])
				break
			}
			out = append(out, line[1:end+1])
			line = line[end+2:]
			continue
		}
		field, rest, _ := strings.Cut(line, " ")
		out = append(out, strings.TrimSpace(field))
		line = rest
	}
	return out
}
