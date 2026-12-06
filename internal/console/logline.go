package console

import (
	"regexp"
	"strings"
	"time"
)

// LogLine is a line of the game's log, read into its parts.
type LogLine struct {
	// Time is the clock time it was written, as the log has it: 12:00:00.
	Time string
	// Thread is the thread that wrote it, where the log says: "Server
	// thread", "Worker-Main-4". Paper's log does not.
	Thread string
	// Level is INFO, WARN, ERROR, FATAL or DEBUG.
	Level   string
	Message string
}

var logParts = regexp.MustCompile(`^\[(\d{2}:\d{2}:\d{2})(?:\] \[([^\]]*)/| )(INFO|WARN|ERROR|FATAL|DEBUG)\]:? ?(.*)$`)

// ParseLog reads a line of the log; false for one that is not the start
// of an entry, as the lines of a stack trace are not.
func ParseLog(line string) (LogLine, bool) {
	m := logParts.FindStringSubmatch(line)
	if m == nil {
		return LogLine{}, false
	}
	return LogLine{Time: m[1], Thread: m[2], Level: m[3], Message: m[4]}, true
}

var stamped = regexp.MustCompile(`^\[\d{2}:\d{2}:\d{2}`)

// Stamped says whether a line starts with the time, as each entry of the
// log does: one that does not goes on from the one before.
func Stamped(line string) bool { return stamped.MatchString(line) }

var (
	chat     = regexp.MustCompile(`^(?:\[Not Secure\] )?<([^>]{1,40})> (.*)$`)
	joinLeft = regexp.MustCompile(`^([A-Za-z0-9_]{1,16})(?:\[[^\]]*\])? (joined|left) the game$`)
)

// Chat is who said what, for a message that is a player's chat.
func Chat(message string) (name, text string, ok bool) {
	m := chat.FindStringSubmatch(message)
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}

// JoinOrLeave is who joined or left, for a message that says so.
func JoinOrLeave(message string) (name string, joined, ok bool) {
	m := joinLeft.FindStringSubmatch(StripCodes(message))
	if m == nil {
		return "", false, false
	}
	return m[1], m[2] == "joined", true
}

// At is the time of day a log line gives, on the day that makes it the
// latest such time not after now.
func At(clock string, now time.Time) (time.Time, bool) {
	t, err := time.ParseInLocation("15:04:05", clock, now.Location())
	if err != nil {
		return time.Time{}, false
	}
	at := time.Date(now.Year(), now.Month(), now.Day(), t.Hour(), t.Minute(), t.Second(), 0, now.Location())
	if at.After(now.Add(time.Minute)) {
		at = at.AddDate(0, 0, -1)
	}
	return at, true
}

// The game and its loader, as the first lines of its log say them.
var software = []struct {
	re   *regexp.Regexp
	name func(m []string) string
}{
	{regexp.MustCompile(`Loading Minecraft (\S+) with Fabric Loader (\S+)`), func(m []string) string { return "Fabric " + m[1] }},
	{regexp.MustCompile(`Loading Minecraft (\S+) with Quilt Loader (\S+)`), func(m []string) string { return "Quilt " + m[1] }},
	{regexp.MustCompile(`NeoForge mod loading, version ([^ ,]+), for MC ([^ ,]+)`), func(m []string) string { return "NeoForge " + m[2] }},
	{regexp.MustCompile(`Forge mod loading, version ([^ ,]+), for MC ([^ ,]+)`), func(m []string) string { return "Forge " + m[2] }},
	{regexp.MustCompile(`This server is running ([A-Za-z]+) version (\S+)`), func(m []string) string { return m[1] + " " + strings.SplitN(m[2], "-", 2)[0] }},
	{regexp.MustCompile(`Starting minecraft server version (\S+)`), func(m []string) string { return "Minecraft " + m[1] }},
}

// Software is the game and its loader, as the first lines of a run's log
// say them: "Fabric 1.21.1", "Paper 1.21.4"; "" where they do not.
func Software(head []string) string {
	for _, s := range software {
		for _, l := range head {
			if m := s.re.FindStringSubmatch(l); m != nil {
				return s.name(m)
			}
		}
	}
	return ""
}
