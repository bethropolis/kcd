package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/bethropolis/kcd/internal/doctor"
	"github.com/bethropolis/kcd/internal/termcolor"
	"github.com/urfave/cli/v3"
)

var doctorCmd = &cli.Command{
	Name:  "doctor",
	Usage: "Check runtime dependencies and configuration",
	Action: func(ctx context.Context, cmd *cli.Command) error {
		checks := doctor.Run(configPathFor(cmd))
		if renderDoctorChecks(os.Stdout, checks, termcolor.For(os.Stdout)) {
			return cli.Exit("", 1)
		}
		return nil
	},
}

// renderDoctorChecks writes one line per check plus the summary, and
// reports whether any required (non-optional) check failed.
func renderDoctorChecks(w io.Writer, checks []doctor.Check, palette termcolor.Palette) bool {
	anyFailed := false
	for _, ch := range checks {
		switch {
		case ch.Pass:
			fmt.Fprintf(w, "%s %s\n", palette.Paint(termcolor.StyleGreen, "✓"), ch.Name)
		case ch.Optional:
			fmt.Fprintf(w, "%s %s (optional) — %s\n", palette.Paint(termcolor.StyleRed, "•"), ch.Name, ch.Detail)
		default:
			fmt.Fprintf(w, "%s %s — %s\n", palette.Paint(termcolor.StyleRed, "✗"), ch.Name, ch.Detail)
			anyFailed = true
		}
	}
	if anyFailed {
		fmt.Fprintln(w, "\nSome checks failed.")
		return true
	}
	fmt.Fprintln(w, "\nAll checks passed.")
	return false
}
