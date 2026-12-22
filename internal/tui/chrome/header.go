package chrome

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/mrecachinas/tango/internal/metrics"
	"github.com/mrecachinas/tango/internal/theme"
)

const miniSparkWidth = 8

// HeaderHeight is independent of terminal width, so toggling the metric grid
// never surprises the layout. The root owns the M binding.
func HeaderHeight(expanded bool) int {
	if expanded {
		return 4
	}
	return 1
}

// Header returns exactly HeaderHeight(expanded) lines of width cells.
func Header(snap metrics.Snapshot, width int, expanded bool) string {
	line := compactHeader(snap, headerBadges(snap), width, expanded)
	if !expanded {
		return line
	}
	return line + "\n" + expandedHeader(snap, width)
}

// headerBadges returns styled safety and replica-health badges, most important first.
func headerBadges(snap metrics.Snapshot) []string {
	t := theme.Current()
	var out []string
	if snap.ReadOnly {
		out = append(out, t.Warn.Render("READ-ONLY"))
	}
	if rs := snap.ReplicaSet; rs != nil && rs.Members > 0 {
		style := t.OK
		if !snap.Connected || snap.Err != nil || rs.Healthy < rs.Members {
			style = t.Err
		}
		out = append(out, style.Render(fmt.Sprintf("rs %d/%d", rs.Healthy, rs.Members)))
	}
	return out
}

func compactHeader(snap metrics.Snapshot, badges []string, width int, expanded bool) string {
	if width <= 0 {
		return ""
	}
	t := theme.Current()
	var badgeParts []string
	// Keep a readable connection identity even when safety badges are present.
	for _, part := range badges {
		candidate := strings.Join(append(badgeParts, part), "  ")
		if ansi.StringWidth(candidate)+2+min(8, width) > width {
			break
		}
		badgeParts = append(badgeParts, part)
	}
	right := strings.Join(badgeParts, "  ")
	room := width
	if right != "" {
		room -= ansi.StringWidth(right) + 2
	}
	host := strings.TrimSpace(theme.PlainLine(snap.HostLabel))
	if host == "" {
		host = "connecting…"
	}
	connected := snap.Connected && snap.Err == nil
	dot := t.OK.Render("●")
	if !connected {
		dot = t.Err.Render("●")
		reason := "connecting"
		if snap.Err != nil {
			reason = theme.PlainLine(snap.Err.Error())
		}
		status := t.Err.Render("disconnected") + " " + t.Muted.Render("("+reason+")")
		// Keep the error status before its lower-priority host and reason when
		// the terminal is too narrow to display all three.
		if ansi.StringWidth(dot+" "+host+" · "+status) > room {
			left := dot + " " + status
			return sides(ansi.Truncate(left, room, "…"), right, width)
		}
		left := dot + " " + t.Text.Render(host) + t.Faint.Render(" · ") + status
		return sides(left, right, width)
	}
	identity := dot + " " + t.Text.Render(host)
	version := theme.PlainLine(snap.Version)
	if version == "" {
		version = "?"
	}
	identity += t.Faint.Render(" · ") + t.Muted.Render("v") + t.Text.Render(version)
	if snap.StatsErr != nil {
		// Uptime and the counters would all read zero.
		left := identity + "   " + t.Muted.Render("ping ") + t.Text.Render(fmt.Sprintf("%.1fms", snap.PingMS)) +
			"  " + t.Muted.Render("server stats unavailable")
		if ansi.StringWidth(left) > room {
			left = ansi.Truncate(identity, room, "…")
		}
		return sides(left, right, width)
	}
	uptime := t.Faint.Render(" · ") + t.Muted.Render("up ") + t.Text.Render(duration(snap.Uptime))
	ops := t.Muted.Render("ops ") + t.Text.Render(fmt.Sprintf("%.0f/s", snap.OpsPerSec))
	spark := " " + Sparkline(snap.History.Ops, miniSparkWidth)
	conns := "  " + t.Muted.Render("conns ") + t.Text.Render(fmt.Sprintf("%d", snap.ConnectionsCurrent))
	ping := "  " + t.Muted.Render("ping ") + t.Text.Render(fmt.Sprintf("%.1fms", snap.PingMS))
	mem := "  " + t.Muted.Render("mem ") + t.Text.Render(fmt.Sprintf("%.0fMB", snap.MemoryMB))
	build := func(drop int) string {
		left := identity
		if drop < 6 {
			left += uptime
		}
		if !expanded && drop < 5 {
			left += "   " + ops
			if drop < 4 {
				left += spark
			}
			if drop < 2 {
				left += conns
			}
			if drop < 3 {
				left += ping
			}
			if drop < 1 {
				left += mem
			}
		}
		return left
	}
	for drop := 0; drop <= 6; drop++ {
		left := build(drop)
		if ansi.StringWidth(left) <= room {
			return sides(left, right, width)
		}
	}
	return sides(ansi.Truncate(identity, room, "…"), right, width)
}

func duration(d time.Duration) string {
	d = max(0, d)
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	minutes := int(d.Minutes()) % 60
	if days > 0 {
		return fmt.Sprintf("%dd%dh%dm", days, hours, minutes)
	}
	if hours > 0 {
		return fmt.Sprintf("%dh%dm", hours, minutes)
	}
	return fmt.Sprintf("%dm", minutes)
}

type metric struct {
	label, value string
	history      []float64
	gauge        bool
	percent      float64
}

func expandedHeader(snap metrics.Snapshot, width int) string {
	if snap.StatsErr != nil {
		t := theme.Current()
		return theme.FitBox(t.Muted.Render("The server refused serverStatus: "+theme.PlainLine(snap.StatsErr.Error()))+"\n"+
			t.Faint.Render("Grant the clusterMonitor role to see server metrics."), width, 3)
	}
	h := snap.History
	cells := []metric{
		{label: "ops", value: fmt.Sprintf("%.0f/s", snap.OpsPerSec), history: h.Ops},
		{label: "conns", value: fmt.Sprintf("%d · %s avail", snap.ConnectionsCurrent, compactCount(snap.ConnectionsAvailable)), history: h.Connections},
		{label: "ping", value: fmt.Sprintf("%.1fms", snap.PingMS), history: h.Ping},
		{label: "mem", value: fmt.Sprintf("%.0fMB", snap.MemoryMB), history: h.Memory},
		{label: "net", value: fmt.Sprintf("↓%.0f KB/s ↑%.0f KB/s", snap.NetInKBPerSec, snap.NetOutKBPerSec), history: h.NetIn},
		{label: "queue", value: fmt.Sprintf("%.0f", snap.Queue), history: h.Queue},
		{label: "cursors", value: fmt.Sprintf("%.0f", snap.Cursors), history: h.Cursors},
		{label: "cache", value: fmt.Sprintf("%.0f%%", snap.CachePercent), gauge: true, percent: snap.CachePercent},
		{label: "tickets", value: fmt.Sprintf("%.0f%%", snap.TicketsPercent), gauge: true, percent: snap.TicketsPercent},
	}
	// Three columns is the useful maximum for nine metrics in three rows.
	cols := min(3, max(1, (width+2)/38))
	cellWidth := max(0, (width-(cols-1)*2)/cols)
	valueWidths := make([]int, cols)
	for col := range cols {
		for row := range 3 {
			valueWidths[col] = max(valueWidths[col], ansi.StringWidth(cells[row*cols+col].value))
		}
	}
	rows := make([]string, 3)
	for row := range rows {
		var parts []string
		for col := 0; col < cols; col++ {
			parts = append(parts, metricCell(cells[row*cols+col], cellWidth, valueWidths[col]))
		}
		rows[row] = theme.FitWidth(strings.Join(parts, "  "), width)
	}
	return strings.Join(rows, "\n")
}

func compactCount(n int) string {
	if n >= 1_000_000 {
		return fmt.Sprintf("%.1fm", float64(n)/1_000_000)
	}
	if n >= 1000 {
		return fmt.Sprintf("%dk", n/1000)
	}
	return fmt.Sprint(n)
}

func metricCell(m metric, width, valueWidth int) string {
	t := theme.Current()
	label := t.Muted.Render(theme.FitWidth(m.label, 7))
	value := t.Text.Render(m.value)
	if m.gauge {
		value = gaugeStyle(m.percent).Render(m.value)
	}
	valueWidth = min(valueWidth, max(0, width-8))
	value = theme.FitWidth(value, valueWidth)
	vizWidth := min(miniSparkWidth, max(0, width-8-valueWidth-1))
	if vizWidth == 0 {
		return theme.FitWidth(label+" "+value, width)
	}
	viz := Sparkline(m.history, vizWidth)
	if m.gauge {
		viz = Gauge(m.percent, vizWidth)
	}
	return theme.FitWidth(label+" "+value+" "+viz, width)
}
