package views

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/travlytle/xpu-smi-tui/pkg/ui/components"
	"github.com/travlytle/xpu-smi-tui/pkg/ui/styles"
	"github.com/travlytle/xpu-smi-tui/pkg/xpu"
)

// SystemFan is a motherboard fan with its RPM history.
type SystemFan struct {
	xpu.SystemFan
	History []float64
}

// Fans are the system's own fans, set by the model before each render;
// empty when the machine reports none, and then nothing is drawn.
var Fans []SystemFan

// fanColor gives each system fan its own colour from the card palette.
func fanColor(i int) lipgloss.Style {
	return lipgloss.NewStyle().Bold(true).Foreground(styles.GPUColor(i))
}

// renderSystemFansLine is Overview's strip: each fan's name, rpm, duty and
// who sets it, packed to the width.
func renderSystemFansLine(inner int) string {
	if len(Fans) == 0 {
		return ""
	}
	var entries []string
	for _, f := range Fans {
		rpm := styles.RegularText.Render(fmt.Sprintf("%.0f rpm", f.RPM))
		if f.RPM <= 0 && f.DutyPct > 0 {
			rpm = lipgloss.NewStyle().Foreground(styles.ColorDanger).Bold(true).Render("0 rpm") // driven but not turning
		}
		parts := []string{styles.MutedText.Render(f.Label), rpm}
		if f.DutyPct >= 0 {
			parts = append(parts, styles.RegularText.Render(fmt.Sprintf("%.0f%%", f.DutyPct)))
		}
		if f.Control != "" {
			parts = append(parts, styles.SubtleText.Render(f.Control))
		}
		entries = append(entries, strings.Join(parts, " "))
	}
	head := styles.SubtleText.Bold(true).Render("SYSTEM FANS")
	lines := packEntries(entries, inner-lipgloss.Width(head)-2)
	pad := strings.Repeat(" ", lipgloss.Width(head)+2)
	for i := range lines {
		if i == 0 {
			lines[i] = head + "  " + lines[i]
		} else {
			lines[i] = pad + lines[i]
		}
	}
	return strings.Join(lines, "\n")
}

// packEntries lays entries out left to right, three spaces apart, wrapping
// to width.
func packEntries(entries []string, width int) []string {
	var lines []string
	cur, curW := "", 0
	for _, e := range entries {
		w := lipgloss.Width(e)
		if curW > 0 && curW+3+w > width {
			lines, cur, curW = append(lines, cur), "", 0
		}
		if curW > 0 {
			cur, curW = cur+"   ", curW+3
		}
		cur, curW = cur+e, curW+w
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

// renderSystemFansChart is Trends' system fan chart: every fan's rpm over the
// window, as lines on one scale, or a small graph per fan in the per-card
// style. It sits after the temperatures, so case fans can be read against
// the heat they answer to.
func renderSystemFansChart(boxWidth int, perCard bool) string {
	var hist [][]float64
	for _, f := range Fans {
		hist = append(hist, f.History)
	}
	top := fanScale(hist...)
	chartW := boxWidth
	if boxWidth >= 95 {
		chartW = (boxWidth - 4) / 2
	}
	if !perCard {
		zero := 0.0
		series := make([]components.SeriesData, len(Fans))
		for i, f := range Fans {
			series[i] = components.SeriesData{Label: f.Label, Values: f.History, Color: styles.GPUColor(i)}
		}
		return components.RenderMultiTimeSeriesChart(components.MultiChartOptions{
			Title: "System Fans", Unit: "RPM", Width: chartW, Height: minChartH,
			FixedMin: &zero, FixedMax: &top, Series: series,
		})
	}
	inner := chartW - styles.CardStyle.GetHorizontalFrameSize()
	labelW := 0
	for _, f := range Fans {
		labelW = max(labelW, lipgloss.Width(f.Label))
	}
	const valueW = 10
	graphW := max(inner-labelW-valueW-2, 10)
	lines := []string{components.FitHeader(styles.BoldText.Render("System Fans"),
		styles.MutedText.Render(fmt.Sprintf("0–%s RPM", trimFloat(top))), inner)}
	for i, f := range Fans {
		graph := components.RenderMiniGraph(f.History, 0, top, graphW, 1, 0, styles.Heat)
		g := ""
		if len(graph) > 0 {
			g = graph[0]
		}
		label := fanColor(i).Render(f.Label)
		value := styles.RegularText.Render(fmt.Sprintf("%.0f RPM", f.RPM))
		lines = append(lines, label+strings.Repeat(" ", labelW-lipgloss.Width(label))+" "+
			g+strings.Repeat(" ", graphW-lipgloss.Width(g))+" "+
			strings.Repeat(" ", max(valueW-lipgloss.Width(value), 0))+value)
	}
	axis := styles.SubtleText
	lines = append(lines, strings.Repeat(" ", labelW+1)+axis.Render("-60s")+
		strings.Repeat(" ", max(graphW-7, 1))+axis.Render("now"))
	return styles.CardStyle.Width(chartW).Render(strings.Join(lines, "\n"))
}
