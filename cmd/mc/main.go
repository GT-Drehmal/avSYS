// Command mc talks to the Minecraft server a workspace belongs to: its
// console, one command at a time, its log, and a restart. It is the mc in
// a server's terminal and SSH (images/workspace).
package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/GT-Drehmal/avSYS/internal/console"
	"github.com/GT-Drehmal/avSYS/internal/mcproto"
	"github.com/GT-Drehmal/avSYS/internal/rcon"
)

// Where things are in a workspace.
var (
	// pipe is the game's own console input: a line written there is a
	// command typed at the server console.
	pipe    = "/run/avsys/console-in"
	logFile = "/data/logs/latest.log"
	dataDir = "/data"
	// treeFile is the game's command tree with the server's own commands,
	// which the panel keeps here while someone has a terminal open, for
	// completion. See WorkspaceOpened in internal/api.
	treeFile = "/tmp/avsys/commands.json.gz"
)

const usage = `usage: mc <command>

  mc console         the server console: its log, and a line to type commands on
  mc run <command>   run one command and print its answer, e.g. mc run list
  mc logs            follow the server log
  mc restart         save and restart the server process

Starting, stopping and changing versions or mods is done from the avSYS panel.
`

func main() {
	loadEnv()
	args := os.Args[1:]
	if len(args) == 0 {
		fmt.Print(usage)
		return
	}
	switch args[0] {
	case "console":
		os.Exit(consoleCommand())
	case "run":
		line := strings.Join(args[1:], " ")
		if console.Held() && console.Saving(line) {
			fmt.Fprintln(os.Stderr, console.HeldMessage)
			os.Exit(1)
		}
		execRCON(args[1:]...)
	case "logs":
		os.Exit(logs())
	case "restart":
		cmd := exec.Command("rcon-cli", "stop")
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if cmd.Run() != nil {
			os.Exit(1)
		}
		fmt.Println("Server stopped; it starts again on its own.")
	case "complete":
		// What the console offers for a line, one per line: for scripts and
		// tests.
		os.Exit(completeCommand(strings.Join(args[1:], " ")))
	default:
		fmt.Print(usage)
	}
}

// envFile has what the workspace was started with, for sessions sshd
// starts, which do not inherit it: the server's name and how to reach its
// RCON. It is written as a shell would read it, so a shell reads it.
const envFile = "/tmp/avsys/env"

func loadEnv() {
	if _, err := os.Stat(envFile); err != nil {
		return
	}
	out, err := exec.Command("bash", "-c", `. "$0" && env -0`, envFile).Output()
	if err != nil {
		return
	}
	for _, kv := range strings.Split(string(out), "\x00") {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || !(strings.HasPrefix(k, "AVSYS_") || strings.HasPrefix(k, "RCON_")) {
			continue
		}
		if _, set := os.LookupEnv(k); !set {
			_ = os.Setenv(k, v)
		}
	}
}

// execRCON hands over to rcon-cli, as mc did before it was a program.
func execRCON(args ...string) {
	path, err := exec.LookPath("rcon-cli")
	if err != nil {
		fmt.Fprintln(os.Stderr, "rcon-cli is not here:", err)
		os.Exit(1)
	}
	err = syscall.Exec(path, append([]string{"rcon-cli"}, args...), os.Environ())
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

// colourWanted says whether to write colours to f: a terminal, not a dumb
// one, and no NO_COLOR.
func colourWanted(f *os.File) bool {
	return os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "" && os.Getenv("TERM") != "dumb" && term.IsTerminal(int(f.Fd()))
}

// paint is a styled line, or the same without its colours.
func paint(s string, colour bool) string {
	if colour {
		return s
	}
	return console.Plain(s)
}

func consoleCommand() int {
	full := term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd())) && os.Getenv("TERM") != "dumb" && os.Getenv("TERM") != ""
	if !full {
		return plainConsole(os.Stdin, os.Stdout)
	}
	return runTUI()
}

// plainConsole is the console where there is no terminal to draw on: the
// log as it is written, and each line read is typed at the console. Typed
// in from a script, it gives the log a moment to show what happened.
func plainConsole(in io.Reader, out *os.File) int {
	if !console.IsPipe(pipe) {
		fmt.Fprintln(os.Stderr, "The server is not running, or was started before the panel was last updated: restart it for the full console.")
		fmt.Fprintln(os.Stderr, "Commands go over RCON for now; mc logs shows the log.")
		execRCON()
	}
	colour := colourWanted(out)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	lines := make(chan []string)
	go console.Tail(ctx, logFile, 30, 100*time.Millisecond, lines)
	var days dayLines
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case batch := <-lines:
				for _, l := range batch {
					if l, ok := days.line(l); ok {
						fmt.Fprintln(out, paint(l, colour))
					}
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	read := make(chan struct{})
	go func() {
		defer close(read)
		s := bufio.NewScanner(in)
		for s.Scan() {
			line := strings.TrimPrefix(strings.TrimSpace(s.Text()), "/")
			if line == "" {
				continue
			}
			if console.Held() && console.Saving(line) {
				fmt.Fprintln(os.Stderr, console.HeldMessage)
				continue
			}
			if err := console.Send(pipe, line, 5*time.Second); err != nil {
				fmt.Fprintln(os.Stderr, err)
			}
		}
	}()
	select {
	case <-read:
		if f, ok := in.(*os.File); !ok || !term.IsTerminal(int(f.Fd())) {
			select {
			case <-time.After(time.Second):
			case <-ctx.Done():
			}
		}
	case <-ctx.Done():
	}
	cancel()
	<-done
	return 0
}

// logs follows the log, in colour on a terminal.
func logs() int {
	colour := colourWanted(os.Stdout)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	lines := make(chan []string)
	go console.Tail(ctx, logFile, 200, 250*time.Millisecond, lines)
	var days dayLines
	w := bufio.NewWriter(os.Stdout)
	for {
		select {
		case batch := <-lines:
			for _, l := range batch {
				if l, ok := days.line(l); ok {
					fmt.Fprintln(w, paint(l, colour))
				}
			}
			if w.Flush() != nil {
				return 0
			}
		case <-ctx.Done():
			return 0
		}
	}
}

func completeCommand(line string) int {
	tree, err := console.LoadTree(treeFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, "There is no list of commands here yet.")
		return 1
	}
	online, _ := ping()
	c := console.Complete(tree, line, len(line), console.KnownPlayers(dataDir, online.Names))
	for _, s := range c.Suggestions {
		fmt.Println(s)
	}
	if len(c.Suggestions) == 0 {
		for _, h := range c.Hints {
			fmt.Println(strings.TrimSpace(console.HintText(h) + " " + h.Type))
		}
	}
	return 0
}

// ping asks the game who is on, as the server list does: it is not logged,
// and keeps off RCON, where two connections at once can mix up their
// answers.
func ping() (console.Online, error) {
	conn, err := net.DialTimeout("tcp", "localhost:25565", 2*time.Second)
	if err != nil {
		return console.Online{}, err
	}
	defer conn.Close()
	st, err := mcproto.Ping(conn, "localhost")
	if err != nil {
		return console.Online{}, err
	}
	o := console.Online{Count: st.Players.Online, Max: st.Players.Max, Version: console.StripCodes(st.Version.Name)}
	for _, p := range st.Players.Sample {
		// Servers that hide who is on fill the list with an anonymous
		// player or with text.
		if p.Name != "" && p.ID != "00000000-0000-0000-0000-000000000000" {
			o.Names = append(o.Names, console.StripCodes(p.Name))
		}
	}
	return o, nil
}

// rconRun runs one command over RCON, for when the console pipe is not
// there.
func rconRun(command string) (string, error) {
	port := os.Getenv("RCON_PORT")
	if port == "" {
		port = "25575"
	}
	host := os.Getenv("RCON_HOST")
	if host == "" {
		host = "localhost"
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, port), 3*time.Second)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	return rcon.Run(conn, os.Getenv("RCON_PASSWORD"), command)
}

// serverName is the server's name, as the panel calls it.
func serverName() string {
	if n := os.Getenv("AVSYS_SERVER"); n != "" {
		return n
	}
	return filepath.Base(dataDir)
}

// dayLines is the log as printed: each line styled, and a faint line where
// the day changes between the logs it was read from.
type dayLines struct{ day string }

func (d *dayLines) line(l string) (string, bool) {
	day, ok := console.Day(l)
	if !ok {
		return console.Style(l, console.ToneLog), true
	}
	changed := d.day != "" && day != d.day
	d.day = day
	if !changed {
		return "", false
	}
	return console.Style("── "+day+" ──", console.ToneNote), true
}
