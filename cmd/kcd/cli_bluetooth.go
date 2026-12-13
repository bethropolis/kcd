package main

import (
	"fmt"
	"io"
	"os"
	"text/tabwriter"
	"unicode/utf8"

	"github.com/bethropolis/kcd/internal/ipc"
	"github.com/bethropolis/kcd/internal/termcolor"
)

// renderBluetoothList prints the daemon snapshot. Disabled and unavailable
// transports get an explicit message so they cannot look like an empty bond
// list.
func renderBluetoothList(w io.Writer, status *ipc.BluetoothStatusResponse, asJSON bool) error {
	return renderBluetoothListWithPalette(w, status, asJSON, paletteForWriter(w))
}

// paletteForWriter resolves color for file writers; other writers get the
// zero Palette, which is disabled, so buffered output stays plain.
func paletteForWriter(w io.Writer) termcolor.Palette {
	if f, ok := w.(*os.File); ok {
		return termcolor.For(f)
	}
	return termcolor.Palette{}
}

func renderBluetoothListWithPalette(w io.Writer, status *ipc.BluetoothStatusResponse, asJSON bool, pal termcolor.Palette) error {
	if asJSON {
		return printJSON(w, status)
	}
	if !status.Enabled {
		fmt.Fprintln(w, "Bluetooth is disabled in config. Set [bluetooth] enabled = true and restart the daemon.")
		return nil
	}
	if !status.Available && len(status.Devices) == 0 {
		note := status.Note
		if note == "" {
			note = "Bluetooth transport is unavailable; LAN remains active"
		}
		fmt.Fprintln(w, note+".")
		renderLastDialError(w, status, pal)
		return nil
	}
	if len(status.Devices) == 0 {
		fmt.Fprintln(w, "No paired OS Bluetooth devices found.")
		fmt.Fprintln(w, "Bond the phone in the OS first (bluetoothctl on Linux, System Settings on macOS).")
		renderLastDialError(w, status, pal)
		return nil
	}
	if status.Note != "" {
		fmt.Fprintf(w, "Note: %s.\n\n", status.Note)
	}
	renderLastDialError(w, status, pal)
	// The link-owned column appears only when a device reports it, so output
	// for backends that never track link ownership stays unchanged.
	showLinkOwned := false
	for _, device := range status.Devices {
		if device.LinkOwned {
			showLinkOwned = true
			break
		}
	}
	headers := []string{"ADDRESS", "NAME", "PAIRED", "CONNECTED"}
	if showLinkOwned {
		headers = append(headers, "LINK-OWNED")
	}
	rows := make([][]btCell, 0, len(status.Devices)+1)
	header := make([]btCell, len(headers))
	for i, name := range headers {
		header[i] = btCell{plain: name, text: pal.Paint(termcolor.StyleDim, name)}
	}
	rows = append(rows, header)
	for _, device := range status.Devices {
		row := []btCell{
			{plain: device.Address, text: device.Address},
			{plain: orDash(device.Name), text: orDash(device.Name)},
			paintYesNo(pal, device.Paired),
			paintYesNo(pal, device.Connected),
		}
		if showLinkOwned {
			row = append(row, paintYesNo(pal, device.LinkOwned))
		}
		rows = append(rows, row)
	}
	if !pal.Enabled() {
		return writeBluetoothTableTabwriter(w, rows)
	}
	return writeBluetoothTablePadded(w, rows)
}

// btCell pairs painted text with its plain form so column widths can ignore
// escape bytes.
type btCell struct {
	plain string
	text  string
}

func writeBluetoothTableTabwriter(w io.Writer, rows [][]btCell) error {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	for _, row := range rows {
		for i, cell := range row {
			if i > 0 {
				fmt.Fprint(tw, "\t")
			}
			fmt.Fprint(tw, cell.plain)
		}
		fmt.Fprintln(tw)
	}
	return tw.Flush()
}

// writeBluetoothTablePadded pads by visible width because tabwriter counts
// escape bytes, which would misalign colored columns.
func writeBluetoothTablePadded(w io.Writer, rows [][]btCell) error {
	widths := make([]int, len(rows[0]))
	for _, row := range rows {
		for i, cell := range row {
			if n := utf8.RuneCountInString(cell.plain); n > widths[i] {
				widths[i] = n
			}
		}
	}
	for _, row := range rows {
		for i, cell := range row {
			if i == len(row)-1 {
				fmt.Fprint(w, cell.text)
			} else {
				fmt.Fprint(w, termcolor.Pad(cell.text, widths[i]+2))
			}
		}
		fmt.Fprint(w, "\n")
	}
	return nil
}

// renderLastDialError prints the optional dial-failure class only when the
// daemon reported one, keeping output stable for older daemons and backends.
func renderLastDialError(w io.Writer, status *ipc.BluetoothStatusResponse, pal termcolor.Palette) {
	if status.LastDialError != "" {
		fmt.Fprintf(w, "Last dial error: %s\n", pal.Paint(termcolor.StyleYellow, status.LastDialError))
	}
}

func paintYesNo(pal termcolor.Palette, value bool) btCell {
	plain := yesNo(value)
	if value {
		return btCell{plain: plain, text: pal.Paint(termcolor.StyleGreen, plain)}
	}
	return btCell{plain: plain, text: pal.Paint(termcolor.StyleDim, plain)}
}

func yesNo(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}
