package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/bethropolis/kcd/internal/termcolor"
	"github.com/urfave/cli/v3"
)

// plainHelpFixture mirrors real urfave v3 root-help rendering for the
// sections the colorizer touches.
const plainHelpFixture = `NAME:
   kcd - KDE Connect daemon and client

USAGE:
   kcd [global options] [command [command options]]

VERSION:
   dev (commit none, built unknown)

COMMANDS:
   daemon   Run the kcd daemon
   ping     Send a ping notification to a device
   devices  List known devices
   help, h  Shows a list of commands or help for one command

GLOBAL OPTIONS:
   --instance string   Named isolated daemon instance [$KCD_INSTANCE]
   --config string     Path to config file (default: "~/.config/kcd/kcd.toml") [$KCD_CONFIG]
   --log-level string  Log level (debug, info, warn, error, quiet) [$KCD_LOG_LEVEL]
   --color string      Colored output (auto, always, never) (default: "auto")
   --help, -h          show help
`

func enabledPalette(t *testing.T) termcolor.Palette {
	t.Helper()
	termcolor.SetMode(termcolor.ModeAlways)
	t.Cleanup(func() { termcolor.SetMode(termcolor.ModeAuto) })
	return termcolor.For(os.Stdout)
}

func TestPaintExampleLinePreservesSpaces(t *testing.T) {
	palette := enabledPalette(t)
	for _, line := range []string{
		"   kcd devices --os-bonds",
		"   kcd ping <device-id>",
		"   kcd --log-level debug daemon",
	} {
		if got := stripANSIForTest(paintExampleLine(line, palette)); got != line {
			t.Errorf("paintExampleLine(%q) stripped = %q, want spaces preserved", line, got)
		}
	}
}

func TestColorizeHelpStyles(t *testing.T) {
	palette := enabledPalette(t)
	got := colorizeHelp(plainHelpFixture, palette)
	for _, want := range []string{
		"\x1b[1;33mNAME:\x1b[0m",
		"\x1b[1;33mUSAGE:\x1b[0m",
		"\x1b[1;33mCOMMANDS:\x1b[0m",
		"\x1b[1;33mGLOBAL OPTIONS:\x1b[0m",
		"\x1b[1mkcd\x1b[0m - KDE Connect",
		"\x1b[1mkcd\x1b[0m \x1b[33m[global options]\x1b[0m",
		"\x1b[36mping\x1b[0m",
		"\x1b[36mhelp,\x1b[0m \x1b[36mh\x1b[0m",
		"\x1b[36m--config\x1b[0m string",
		"\x1b[36m--help,\x1b[0m \x1b[36m-h\x1b[0m",
		"\x1b[2m[$KCD_CONFIG]\x1b[0m",
		"\x1b[2m(default: \"auto\")\x1b[0m",
		"dev (commit none, built unknown)",
		"Log level (debug, info, warn, error, quiet)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("colorized help missing %q", want)
		}
	}
	if strings.Contains(got, "\x1b[36mstring\x1b[0m") {
		t.Errorf("value-type word must stay plain:\n%q", got)
	}
	if stripped := stripANSIForTest(got); stripped != plainHelpFixture {
		t.Errorf("stripped colorized help != plain fixture")
	}
	if got := colorizeHelp(plainHelpFixture, termcolor.Palette{}); got != plainHelpFixture {
		t.Errorf("disabled palette changed help: %q", got)
	}
}

// TestColorizeHelpEveryCommandWrapped checks that each command name in
// the COMMANDS block of the fixture is cyan-wrapped.
func TestColorizeHelpEveryCommandWrapped(t *testing.T) {
	palette := enabledPalette(t)
	got := colorizeHelp(plainHelpFixture, palette)
	inCommands := false
	for _, line := range strings.Split(plainHelpFixture, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "COMMANDS:" {
			inCommands = true
			continue
		}
		if inCommands && trimmed == "" {
			break
		}
		if !inCommands {
			continue
		}
		name := strings.Fields(trimmed)[0]
		if !strings.Contains(got, "\x1b[36m"+name+"\x1b[0m") {
			t.Errorf("command %q not cyan-wrapped", name)
		}
	}
}

// TestHelpPrinterWriterPalette proves the palette follows the writer:
// a non-file writer stays plain even in always mode, and a pipe file
// under NO_COLOR stays plain while ModeAlways overrides.
func TestHelpPrinterWriterPalette(t *testing.T) {
	defer termcolor.SetMode(termcolor.ModeAuto)
	installColorHelp()
	defer func() { cli.HelpPrinter = cli.DefaultPrintHelp }()

	root := &cli.Command{Name: "kcd", Usage: "test help"}
	var buf bytes.Buffer
	cli.HelpPrinter(&buf, cli.RootCommandHelpTemplate, root)
	if strings.Contains(buf.String(), "\x1b[") {
		t.Fatalf("non-file writer must stay plain: %q", buf.String())
	}

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	t.Setenv("NO_COLOR", "1")
	t.Setenv("TERM", "xterm-256color")
	termcolor.SetMode(termcolor.ModeAuto)
	var buf2 bytes.Buffer
	cli.HelpPrinter(w, cli.RootCommandHelpTemplate, root)
	_ = w.Close()
	plain, _ := readAllPipe(r)
	if strings.Contains(plain, "\x1b[") {
		t.Fatalf("NO_COLOR pipe help must stay plain: %q", plain)
	}

	termcolor.SetMode(termcolor.ModeAlways)
	r2, w2, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close()
	cli.HelpPrinter(w2, cli.RootCommandHelpTemplate, root)
	_ = w2.Close()
	colored, _ := readAllPipe(r2)
	if !strings.Contains(colored, "\x1b[1;33mNAME:\x1b[0m") {
		t.Fatalf("ModeAlways pipe help missing bold header: %q", colored[:min(len(colored), 200)])
	}
	_ = buf2
}

func readAllPipe(r *os.File) (string, error) {
	var b bytes.Buffer
	buf := make([]byte, 4096)
	for {
		n, err := r.Read(buf)
		b.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return b.String(), nil
}
