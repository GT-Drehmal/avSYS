package console

import (
	"testing"
	"time"
)

func TestParseLog(t *testing.T) {
	for line, want := range map[string]LogLine{
		"[12:00:01] [Server thread/INFO]: Done (3.2s)!":  {"12:00:01", "Server thread", "INFO", "Done (3.2s)!"},
		"[12:00:02] [Worker-Main-4/WARN]: Slow":          {"12:00:02", "Worker-Main-4", "WARN", "Slow"},
		"[12:00:03 ERROR]: Could not pass event":         {"12:00:03", "", "ERROR", "Could not pass event"},
		"[12:00:04] [Server thread/INFO]: <Steve> hello": {"12:00:04", "Server thread", "INFO", "<Steve> hello"},
	} {
		got, ok := ParseLog(line)
		if !ok || got != want {
			t.Errorf("%q: %+v, %v", line, got, ok)
		}
	}
	if _, ok := ParseLog("\tat net.minecraft.Foo.bar(Foo.java:12)"); ok || Stamped("java.io.IOException") {
		t.Error("a stack trace's line is read as an entry")
	}
}

func TestChatAndJoins(t *testing.T) {
	if n, s, ok := Chat("[Not Secure] <Steve> hi there"); !ok || n != "Steve" || s != "hi there" {
		t.Errorf("chat: %q %q %v", n, s, ok)
	}
	if _, _, ok := Chat("Steve joined the game"); ok {
		t.Error("a join is read as chat")
	}
	if n, joined, ok := JoinOrLeave("§eAlex joined the game"); !ok || n != "Alex" || !joined {
		t.Errorf("join: %q %v %v", n, joined, ok)
	}
	if n, joined, ok := JoinOrLeave("Alex left the game"); !ok || n != "Alex" || joined {
		t.Errorf("leave: %q %v %v", n, joined, ok)
	}
}

func TestAt(t *testing.T) {
	now := time.Date(2026, 12, 6, 0, 30, 0, 0, time.UTC)
	if at, _ := At("00:10:00", now); !at.Equal(now.Add(-20 * time.Minute)) {
		t.Errorf("today: %v", at)
	}
	// A time later in the day than now was yesterday.
	if at, _ := At("23:50:00", now); !at.Equal(now.Add(-40 * time.Minute)) {
		t.Errorf("yesterday: %v", at)
	}
}

func TestSoftware(t *testing.T) {
	for want, head := range map[string][]string{
		"Fabric 1.21.1":    {"[12:00:00] [main/INFO]: Loading Minecraft 1.21.1 with Fabric Loader 0.16.5"},
		"Paper 1.21.4":     {"[12:00:00 INFO]: This server is running Paper version 1.21.4-232-main@abc (MC: 1.21.4)"},
		"NeoForge 1.21.1":  {"[12:00:00] [main/INFO]: NeoForge mod loading, version 21.1.77, for MC 1.21.1 with MCP 2024"},
		"Minecraft 1.21.4": {"[12:00:00] [Server thread/INFO]: Starting minecraft server version 1.21.4"},
		"":                 {"[12:00:00] [main/INFO]: hello"},
	} {
		if got := Software(head); got != want {
			t.Errorf("%q, not %q", got, want)
		}
	}
}
