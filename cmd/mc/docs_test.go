package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/GT-Drehmal/avSYS/internal/console"
)

// The screen the documentation's picture of mc console shows
// (web/screenshots/terminal-console.ans), drawn as the program draws it.
// Written again with
//
//	DOCS_SCREEN=../../web/screenshots/terminal-console.ans COLS=101 ROWS=27 go test ./cmd/mc -run TestDocsScreen
func TestDocsScreen(t *testing.T) {
	out := os.Getenv("DOCS_SCREEN")
	if out == "" {
		t.Skip("DOCS_SCREEN is not set")
	}
	cols, _ := strconv.Atoi(os.Getenv("COLS"))
	rows, _ := strconv.Atoi(os.Getenv("ROWS"))
	m, _ := newTest(t, cols, rows)
	withTree(t, m)
	st := m.st
	st.software = "Paper 1.21.4"
	st.online = console.Online{Count: 3, Max: 20, Names: []string{"Steve", "Alex", "Notch_Fan"}}
	m.Update(stateMsg(st))
	m.Update(linesMsg{
		"[09:18:02 INFO]: Starting minecraft server version 1.21.4",
		"[09:18:09 INFO]: Preparing level \"world\"",
		"[09:18:14 INFO]: Done (11.874s)! For help, type \"help\"",
		"[11:02:41 INFO]: Steve joined the game",
		"[11:47:10 INFO]: Alex joined the game",
		"[11:52:33 INFO]: <Alex> anyone up for the nether? meet at the portal by spawn",
		"[11:52:40 INFO]: <Steve> on my way",
		"[12:05:12 WARN]: Can't keep up! Is the server overloaded? Running 2034ms or 40 ticks behind",
		"[12:11:57 ERROR]: Could not pass event PlayerInteractEvent to Shopkeepers v2.23.3",
		"java.lang.NullPointerException: Cannot invoke \"org.bukkit.Location.getWorld()\" because \"loc\" is null",
		"\tat com.nisovin.shopkeepers.ShopkeepersPlugin.onInteract(ShopkeepersPlugin.java:412)",
		"\tat org.bukkit.plugin.java.JavaPluginLoader$1.execute(JavaPluginLoader.java:80)",
		"\tat org.bukkit.plugin.RegisteredListener.callEvent(RegisteredListener.java:70)",
		"\tat io.papermc.paper.plugin.manager.PaperEventManager.callEvent(PaperEventManager.java:54)",
		"[12:24:06 INFO]: Notch_Fan joined the game",
	})
	m.add("time set day", console.ToneInput)
	m.Update(linesMsg{"[12:29:51 INFO]: Set the time to 1000"})
	typeIn(m, "ti")
	x, y := m.cursorAt()
	screen := strings.ReplaceAll(m.View().Content, "\n", "\r\n")
	data := fmt.Sprintf("\x1b[2J\x1b[H%s\x1b[%d;%dH", screen, y+1, x+1)
	if err := os.WriteFile(out, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}
