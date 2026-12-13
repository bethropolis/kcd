package main

import (
	"bytes"
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/bethropolis/kcd/internal/termcolor"
	"github.com/urfave/cli/v3"
)

// commandPaths walks the real command tree and returns every visible
// command's full path ("kcd sms send") with its command.
func commandPaths(root *cli.Command) map[string]*cli.Command {
	paths := map[string]*cli.Command{}
	var walk func(cmd *cli.Command, prefix string)
	walk = func(cmd *cli.Command, prefix string) {
		path := cmd.Name
		if prefix != "" {
			path = prefix + " " + cmd.Name
		}
		if !cmd.Hidden {
			paths[path] = cmd
		}
		for _, sub := range cmd.Commands {
			walk(sub, path)
		}
	}
	walk(root, "")
	return paths
}

func TestHelpExamplesCoverEveryCommand(t *testing.T) {
	root := newRootCommand()
	for path := range commandPaths(root) {
		if len(helpExamples[path]) == 0 {
			t.Errorf("command %q has no examples", path)
		}
	}
}

var realIDPattern = regexp.MustCompile(`\b[0-9a-f]{32}\b|\b[0-9a-f]{8}_[0-9a-f]{4}_[0-9a-f]{4}_[0-9a-f]{4}_[0-9a-f]{12}\b`)

func TestHelpExamplesParseAgainstTree(t *testing.T) {
	root := newRootCommand()
	paths := commandPaths(root)
	for path, examples := range helpExamples {
		if _, ok := paths[path]; !ok {
			t.Errorf("registry key %q is not a real command path", path)
		}
		for _, ex := range examples {
			if strings.HasPrefix(ex.Cmd, "$") {
				t.Errorf("%s: example %q starts with a prompt", path, ex.Cmd)
			}
			if realIDPattern.MatchString(ex.Cmd) {
				t.Errorf("%s: example %q looks like a real device ID", path, ex.Cmd)
			}
			validateExamplePath(t, root, path, ex.Cmd)
		}
	}
}

// validateExamplePath parses an example's tokens against the real tree:
// the command path must resolve and every --flag must exist on the
// resolved command (global root flags allowed at the root position).
func validateExamplePath(t *testing.T, root *cli.Command, registryPath, cmdline string) {
	t.Helper()
	tokens := strings.Fields(cmdline)
	if len(tokens) == 0 || tokens[0] != "kcd" {
		t.Errorf("%s: example %q does not start with kcd", registryPath, cmdline)
		return
	}
	current := root
	i := 1
	for i < len(tokens) {
		token := tokens[i]
		if strings.HasPrefix(token, "-") {
			name := strings.TrimLeft(strings.SplitN(token, "=", 2)[0], "-")
			flag := findFlag(current, name)
			if flag == nil && current != root {
				flag = findFlag(root, name)
			}
			if flag == nil {
				t.Errorf("%s: example %q uses unknown flag --%s on %s", registryPath, cmdline, name, current.FullName())
				return
			}
			_, isBool := flag.(*cli.BoolFlag)
			if !isBool && !strings.Contains(token, "=") && i+1 < len(tokens) {
				i++ // consume the flag's value
			}
			i++
			continue
		}
		next := findSubcommand(current, token)
		if next == nil {
			break // positional argument: path resolution is done
		}
		current = next
		i++
	}
}

func findFlag(cmd *cli.Command, name string) cli.Flag {
	for _, f := range cmd.Flags {
		for _, n := range f.Names() {
			if n == name {
				return f
			}
		}
	}
	return nil
}

func findSubcommand(cmd *cli.Command, name string) *cli.Command {
	for _, sub := range cmd.Commands {
		if sub.HasName(name) {
			return sub
		}
	}
	return nil
}

// TestHelpPrinterAppendsExamplesOnPipe: the EXAMPLES block is content, so
// it appears uncolored on a pipe (non-file writer) too.
func TestHelpPrinterAppendsExamplesOnPipe(t *testing.T) {
	defer termcolor.SetMode(termcolor.ModeAuto)
	installColorHelp()
	root := newRootCommand()
	var buf bytes.Buffer
	cli.HelpPrinter(&buf, cli.RootCommandHelpTemplate, root)
	out := buf.String()
	if !strings.Contains(out, "EXAMPLES:") {
		t.Fatalf("pipe help missing EXAMPLES block:\n%s", out)
	}
	if strings.Contains(out, "\x1b[") {
		t.Fatalf("pipe help must stay plain: %q", out[:200])
	}
}

// TestNestedHelpWritesToStdout pins the stream routing: --help goes to
// stdout (with examples), usage errors to stderr.
func TestNestedHelpWritesToStdout(t *testing.T) {
	defer termcolor.SetMode(termcolor.ModeAuto)
	installColorHelp()
	root := newRootCommand()
	var outBuf, errBuf bytes.Buffer
	root.Writer = &outBuf
	root.ErrWriter = &errBuf
	root.ExitErrHandler = func(context.Context, *cli.Command, error) {}
	if err := root.Run(context.Background(), []string{"kcd", "sms", "send", "--help"}); err != nil {
		t.Fatalf("help run: %v", err)
	}
	if !strings.Contains(outBuf.String(), "NAME:") || !strings.Contains(outBuf.String(), "EXAMPLES:") {
		t.Fatalf("sms send help missing from stdout:\n%s", outBuf.String())
	}
	if errBuf.Len() != 0 {
		t.Fatalf("help leaked to stderr: %q", errBuf.String())
	}

	root2 := newRootCommand()
	var out2, err2 bytes.Buffer
	root2.Writer = &out2
	root2.ErrWriter = &err2
	root2.ExitErrHandler = func(context.Context, *cli.Command, error) {}
	_ = root2.Run(context.Background(), []string{"kcd", "sms", "send", "--bogus-flag"})
	if !strings.Contains(err2.String(), "Incorrect Usage") {
		t.Fatalf("usage error must go to stderr, got stdout=%q stderr=%q", out2.String(), err2.String())
	}
}
