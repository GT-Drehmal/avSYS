package console

import (
	"regexp"
	"strconv"
	"strings"
)

// The game's formatting codes and its log's levels, as a terminal's colours,
// as the panel's Console shows them (web/src/lib/mctext.ts and Console.tsx).
// The game's sixteen colours are the terminal's own sixteen, so they read
// on whatever theme it has; a server's own colour (§x and six digits) is
// sent as it is, and the terminal side brings it down to what it can show.
// Without colour (NO_COLOR, a dumb terminal, or not a terminal at all) the
// same text goes out with no codes: see Plain.

// sgr are the game's colours as the terminal's, by code.
var sgr = map[byte]string{
	'0': "30", '1': "34", '2': "32", '3': "36", '4': "31", '5': "35", '6': "33", '7': "37",
	'8': "90", '9': "94", 'a': "92", 'b': "96", 'c': "91", 'd': "95", 'e': "93", 'f': "97",
}

// styleCodes are the game's styles: l bold, m struck through, n underlined,
// o italic. k, scrambled in the game, is shown as it is.
var styleCodes = map[byte]string{'l': "1", 'm': "9", 'n': "4", 'o': "3"}

const reset = "\x1b[0m"

// Codes are the game's § codes in text as the terminal's, ended with a
// reset where any were used. A § with nothing after it is dropped, and one
// before a letter that is no code is dropped with the letter, as the game
// does.
func Codes(text string) string {
	if !strings.Contains(text, "§") {
		return text
	}
	var b strings.Builder
	styled := false
	colour := ""
	styles := map[byte]bool{}
	for i := 0; i < len(text); {
		if !strings.HasPrefix(text[i:], "§") {
			b.WriteByte(text[i])
			i++
			continue
		}
		i += len("§")
		if i >= len(text) {
			break
		}
		code := lower(text[i])
		i++
		switch {
		case code == 'x':
			if hex, ok := hexAt(text, i); ok {
				colour, styles = truecolour(hex), map[byte]bool{}
				i += 6 * (len("§") + 1)
				b.WriteString(reset + "\x1b[" + colour + "m")
				styled = true
			}
		case sgr[code] != "":
			colour, styles = sgr[code], map[byte]bool{}
			b.WriteString(reset + "\x1b[" + colour + "m")
			styled = true
		case code == 'r':
			colour, styles = "", map[byte]bool{}
			if styled {
				b.WriteString(reset)
			}
		case styleCodes[code] != "" && !styles[code]:
			styles[code] = true
			b.WriteString("\x1b[" + styleCodes[code] + "m")
			styled = true
		}
	}
	if styled {
		b.WriteString(reset)
	}
	return b.String()
}

func lower(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

// hexAt is six § and a hex digit each, from i on: a server's own colour.
func hexAt(text string, i int) (string, bool) {
	var hex []byte
	for k := 0; k < 6; k++ {
		if !strings.HasPrefix(text[min(i, len(text)):], "§") {
			return "", false
		}
		i += len("§")
		if i >= len(text) {
			return "", false
		}
		d := lower(text[i])
		if !(d >= '0' && d <= '9' || d >= 'a' && d <= 'f') {
			return "", false
		}
		hex = append(hex, d)
		i++
	}
	return string(hex), true
}

func truecolour(hex string) string {
	n, _ := strconv.ParseUint(hex, 16, 32)
	return "38;2;" + strconv.Itoa(int(n>>16&0xff)) + ";" + strconv.Itoa(int(n>>8&0xff)) + ";" + strconv.Itoa(int(n&0xff))
}

// StripCodes is text without the game's § codes.
func StripCodes(text string) string {
	if !strings.Contains(text, "§") {
		return text
	}
	return Plain(Codes(text))
}

// Clean is a line from the log or the game safe to put on a terminal: no
// control characters, so that nothing written to the log can move the
// cursor or change the terminal; a tab is spaces.
func Clean(line string) string {
	dirty := false
	for _, r := range line {
		if r < 0x20 || r == 0x7f || r >= 0x80 && r < 0xa0 {
			dirty = true
			break
		}
	}
	if !dirty {
		return line
	}
	var b strings.Builder
	for _, r := range line {
		switch {
		case r == '\t':
			b.WriteString("    ")
		case r < 0x20 || r == 0x7f || r >= 0x80 && r < 0xa0:
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

var ansiCode = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// Plain is styled text without its colours.
func Plain(s string) string { return ansiCode.ReplaceAllString(s, "") }

// Lines of the log in both layouts: "[12:00:00 INFO]: ..." (Paper) and
// "[12:00:00] [Server thread/INFO]: ..." (vanilla, Fabric, Forge).
var logLine = regexp.MustCompile(`^(\[\d{2}:\d{2}:\d{2}(?:\] \[[^\]]*/| ))(INFO|WARN|ERROR|FATAL|DEBUG)(\]:?)(.*)$`)

// RCONNoise is what the game logs for each connection over RCON, which the
// panel's Console leaves out too.
var RCONNoise = regexp.MustCompile(`Thread RCON Client \S+ (started|shutting down)$`)

// Tone is how a line is shown.
type Tone int

const (
	// ToneLog is a line of the game's log.
	ToneLog Tone = iota
	// ToneInput is a command typed here.
	ToneInput
	// ToneOutput is the game's answer to one, where it comes back here.
	ToneOutput
	// ToneError is something this console says went wrong.
	ToneError
	// ToneNote is something this console says.
	ToneNote
)

const (
	faint  = "\x1b[2m"
	yellow = "\x1b[33m"
	red    = "\x1b[31m"
	accent = "\x1b[38;5;141m" // amethyst, as the login screen has it
	bright = "\x1b[1m"
)

// Style is a line as the terminal shows it, with colours: the time and
// level faint, a warning yellow and an error red, the game's codes in
// their colours. Lines are Cleaned first.
func Style(line string, tone Tone) string {
	line = Clean(line)
	switch tone {
	case ToneInput:
		return accent + "> " + line + reset
	case ToneOutput:
		return bright + Codes(line) + reset
	case ToneError:
		return red + line + reset
	case ToneNote:
		return faint + line + reset
	}
	m := logLine.FindStringSubmatch(line)
	if m == nil {
		return Codes(line)
	}
	head := faint + m[1] + m[2] + m[3] + reset
	switch m[2] {
	case "WARN":
		return head + yellow + recolour(Codes(m[4]), yellow) + reset
	case "ERROR", "FATAL":
		return head + red + recolour(Codes(m[4]), red) + reset
	}
	return head + Codes(m[4])
}

// recolour keeps a line's own colour after each reset the game's codes put
// in it.
func recolour(s, colour string) string {
	return strings.ReplaceAll(s, reset, reset+colour)
}
