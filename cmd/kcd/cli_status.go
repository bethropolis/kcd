package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"
	"unicode/utf8"

	"github.com/bethropolis/kcd/internal/ipc"
	"github.com/bethropolis/kcd/internal/termcolor"
	"github.com/urfave/cli/v3"
)

var statusCmd = &cli.Command{
	Name:  "status",
	Usage: "Show daemon status and runtime information",
	Flags: []cli.Flag{
		jsonFlag,
	},
	Action: func(ctx context.Context, cmd *cli.Command) error {
		cl, err := getClient(cmd)
		if err != nil {
			return err
		}
		st, err := cl.Status()
		if err != nil {
			return err
		}
		if cmd.Bool("json") {
			return printJSON(os.Stdout, st)
		}
		fmt.Print(formatStatus(st))
		return nil
	},
}

// formatStatus renders the human-readable `kcd status` output.
func formatStatus(st *ipc.StatusResponse) string {
	return formatStatusWithPalette(st, termcolor.For(os.Stdout))
}

// formatStatusWithPalette renders status with palette applied to label and state tokens only.
func formatStatusWithPalette(st *ipc.StatusResponse, palette termcolor.Palette) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s (up %s)\n", palette.Paint(termcolor.StyleDim, "kcd"), st.Version, st.UptimeHuman)
	fmt.Fprintf(&b, "\n%s   %s\n", palette.Paint(termcolor.StyleDim, "Socket:"), st.SocketPath)
	fmt.Fprintf(&b, "%s   %s\n", palette.Paint(termcolor.StyleDim, "Config:"), st.ConfigPath)
	if st.TCPPort > 0 {
		fmt.Fprintf(&b, "%s   tcp :%d\n", palette.Paint(termcolor.StyleDim, "Listen:"), st.TCPPort)
	}
	fmt.Fprintf(&b, "\n%s  %d known, %d connected\n", palette.Paint(termcolor.StyleDim, "Devices:"), st.DeviceCount, st.ConnectedCount)
	if len(st.Devices) > 0 {
		b.WriteString(formatStatusTable(palette, st.Devices))
	}
	fmt.Fprintf(&b, "\n%s (%d): %s\n", palette.Paint(termcolor.StyleDim, "Plugins"), len(st.Plugins), strings.Join(st.Plugins, ", "))
	return b.String()
}

// formatStatusTable pads by visible width because tabwriter counts ANSI bytes and would misalign painted cells; the uncolored path stays on tabwriter so off output is byte-identical.
func formatStatusTable(palette termcolor.Palette, devices []ipc.StatusDevice) string {
	headers := []string{"NAME", "ID", "TYPE", "STATE", "ADDR", "BATTERY", "LAST SEEN"}
	rows := make([][]string, 0, len(devices)+1)
	rows = append(rows, headers)
	for _, d := range devices {
		rows = append(rows, []string{
			d.Name, shortDeviceID(d.ID), d.Type, d.State,
			orDash(d.Addr), formatStatusBattery(d.Battery), formatSeenAge(d.LastSeen),
		})
	}
	if !palette.Enabled() {
		var tabbed strings.Builder
		for _, row := range rows {
			tabbed.WriteString(strings.Join(row, "\t"))
			tabbed.WriteByte('\n')
		}
		var out strings.Builder
		w := tabwriter.NewWriter(&out, 0, 4, 2, ' ', 0)
		_, _ = w.Write([]byte(tabbed.String()))
		_ = w.Flush()
		return out.String()
	}
	widths := make([]int, len(headers))
	for _, row := range rows {
		for i, cell := range row {
			if w := utf8.RuneCountInString(cell); w > widths[i] {
				widths[i] = w
			}
		}
	}
	var b strings.Builder
	for rowIndex, row := range rows {
		for i, cell := range row {
			painted := cell
			switch {
			case rowIndex == 0:
				painted = palette.Paint(termcolor.StyleDim, cell)
			case i == 3:
				painted = paintStatusState(palette, cell)
			}
			if i < len(row)-1 {
				b.WriteString(termcolor.Pad(painted, widths[i]+2))
			} else {
				b.WriteString(painted)
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// paintStatusState colors only the STATE token, leaving IDs and addresses plain for copying.
func paintStatusState(palette termcolor.Palette, state string) string {
	switch state {
	case "PAIRED":
		return palette.Paint(termcolor.StyleGreen, state)
	case "PAIR_REQUESTED", "PAIR_REQUESTED_BY_PEER":
		return palette.Paint(termcolor.StyleYellow, state)
	default:
		return palette.Paint(termcolor.StyleDim, state)
	}
}

// shortDeviceID shows the leading segment of a device ID.
func shortDeviceID(id string) string {
	if i := strings.Index(id, "_"); i > 0 {
		return id[:i]
	}
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// formatStatusBattery renders a cached reading, or a dash when unknown.
func formatStatusBattery(b *ipc.StatusBattery) string {
	if b == nil {
		return "—"
	}
	if b.Charging {
		return fmt.Sprintf("%d%%+", b.Charge)
	}
	return fmt.Sprintf("%d%%", b.Charge)
}

// formatSeenAge renders an RFC3339 timestamp as a relative age.
func formatSeenAge(ts string) string {
	if ts == "" {
		return "never"
	}
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return ts
	}
	d := time.Since(t)
	switch {
	case d < 0:
		return "now"
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return t.Format("2006-01-02")
	}
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}
