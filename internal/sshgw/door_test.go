package sshgw

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestAddressKey(t *testing.T) {
	for addr, want := range map[string]string{
		"203.0.113.7:51000":                     "203.0.113.7",
		"[::ffff:203.0.113.7]:51000":            "203.0.113.7",
		"[2001:db8:1:2:aaaa:bbbb:cccc:dddd]:22": "2001:db8:1:2::/64",
		"[2001:db8:1:2::1]:22":                  "2001:db8:1:2::/64",
		"[2001:db8:1:3::1]:22":                  "2001:db8:1:3::/64",
	} {
		a, err := net.ResolveTCPAddr("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		if got := addressKey(a); got != want {
			t.Errorf("%s: %s, want %s", addr, got, want)
		}
	}
}

// clock is a time a test moves on by hand.
type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func testDoor(lim limits) (*door, *clock) {
	c := &clock{t: time.Unix(1_000_000, 0)}
	d := newDoor(lim)
	d.now = c.now
	return d, c
}

var testLimits = limits{handshake: time.Second, waiting: 4, waitingPerAddress: 2, failures: 3, refill: time.Minute, addresses: 100, report: time.Minute}

// An address that keeps failing to sign in is turned away, until a little
// time has passed; others are not; and signing in clears its failures.
func TestDoorTurnsAwayAfterFailures(t *testing.T) {
	d, c := testDoor(testLimits)
	fail := func(key string) {
		t.Helper()
		if !d.enter(key) {
			t.Fatalf("%s turned away", key)
		}
		d.left(key, false)
	}
	for i := 0; i < 3; i++ {
		fail("a")
	}
	if d.enter("a") {
		t.Fatal("let in after 3 failures")
	}
	fail("b")
	c.t = c.t.Add(59 * time.Second)
	if d.enter("a") {
		t.Fatal("let in before a minute")
	}
	c.t = c.t.Add(time.Second)
	fail("a")
	if d.enter("a") {
		t.Fatal("let in twice a minute")
	}
	// Long enough for every failure to be forgotten, and the address too.
	c.t = c.t.Add(3 * time.Minute)
	fail("a")
	fail("a")
	if !d.enter("a") {
		t.Fatal("turned away with one failure left")
	}
	d.left("a", true)
	for i := 0; i < 3; i++ {
		fail("a")
	}
	c.t = c.t.Add(10 * time.Minute)
	if !d.enter("a") {
		t.Fatal("still turned away")
	}
	d.left("a", true)
	if _, ok := d.addrs["a"]; ok {
		t.Error("an address with nothing against it is remembered")
	}
}

// Connections let in together that all fail leave their address waiting
// no longer than one that failed alone.
func TestDoorFailuresTogether(t *testing.T) {
	d, c := testDoor(testLimits)
	together := func() {
		t.Helper()
		for i := 0; i < 2; i++ {
			if !d.enter("a") {
				t.Fatal("turned away")
			}
		}
		d.left("a", false)
		d.left("a", false)
	}
	together()
	// One try left, and two let in on it.
	together()
	if d.enter("a") {
		t.Fatal("let in with no tries left")
	}
	c.t = c.t.Add(time.Minute)
	if !d.enter("a") {
		t.Fatal("turned away a minute after its last failure")
	}
}

// Only so many connections wait to sign in, from one address and in all.
func TestDoorWaiting(t *testing.T) {
	d, _ := testDoor(testLimits)
	for i := 0; i < 2; i++ {
		if !d.enter("a") {
			t.Fatal("a turned away")
		}
	}
	if d.enter("a") {
		t.Fatal("a third from one address let in")
	}
	if !d.enter("b") || !d.enter("c") {
		t.Fatal("others turned away")
	}
	if d.enter("d") {
		t.Fatal("a fifth let in")
	}
	d.left("a", true)
	if !d.enter("d") {
		t.Fatal("turned away once one had signed in")
	}
}

// However many addresses knock, only so many are remembered, and none
// waiting to sign in is forgotten.
func TestDoorRemembersSoMany(t *testing.T) {
	lim := testLimits
	lim.waiting, lim.addresses = 1000, 10
	d, _ := testDoor(lim)
	if !d.enter("waiting") {
		t.Fatal("turned away")
	}
	for i := 0; i < 500; i++ {
		key := fmt.Sprint(i)
		if !d.enter(key) {
			t.Fatalf("%s turned away", key)
		}
		d.left(key, false)
	}
	if len(d.addrs) > 10 {
		t.Errorf("%d addresses remembered", len(d.addrs))
	}
	if a := d.addrs["waiting"]; a == nil || a.waiting != 1 {
		t.Error("one waiting to sign in was forgotten")
	}
}

// Refusals are summed up in one line, and a quiet spell says nothing.
func TestDoorReport(t *testing.T) {
	d, _ := testDoor(testLimits)
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	for i := 0; i < 50; i++ {
		if d.enter("a") {
			d.left("a", false)
		}
	}
	d.report(log)
	if n := strings.Count(logs.String(), "\n"); n != 1 || !strings.Contains(logs.String(), "failed=3 turned_away=47 blocked=1") {
		t.Errorf("%d lines: %s", n, logs.String())
	}
	logs.Reset()
	d.report(log)
	if logs.Len() != 0 {
		t.Errorf("a quiet spell: %s", logs.String())
	}
}

// limitedGateway is gateway with limits of its own.
func limitedGateway(t *testing.T, lim limits) (addr string, steve ssh.Signer) {
	t.Helper()
	ws := &workspace{key: signer(t), seen: make(chan string, 100)}
	steve = signer(t)
	g, _ := unservedGateway(t, ws, ws.key, steve)
	g.limits = &lim
	return serve(t, g), steve
}

// greeted says whether the gateway at addr says hello to a new connection,
// rather than closing it.
func greeted(t *testing.T, addr string) bool {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	line, _ := bufio.NewReader(c).ReadString('\n')
	return strings.HasPrefix(line, "SSH-2.0-avSYS")
}

// waitingConn is a connection that says hello and then nothing.
func waitingConn(t *testing.T, addr string) net.Conn {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if line, _ := bufio.NewReader(c).ReadString('\n'); !strings.HasPrefix(line, "SSH-2.0-avSYS") {
		t.Fatalf("not let in: %q", line)
	}
	return c
}

// Only keys are taken: a password or keyboard-interactive is not even
// offered.
func TestGatewayTakesOnlyKeys(t *testing.T) {
	addr, _, _, _ := gateway(t)
	_, err := ssh.Dial("tcp", addr, &ssh.ClientConfig{
		User: "world.alpha",
		Auth: []ssh.AuthMethod{ssh.Password("hunter2"), ssh.KeyboardInteractive(func(string, string, []string, []bool) ([]string, error) {
			t.Error("asked a question")
			return nil, nil
		})},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         5 * time.Second,
	})
	if err == nil || !strings.Contains(err.Error(), "no supported methods remain") {
		t.Errorf("%v", err)
	}
}

// An agent full of keys, the right one last, gets in every time, and does
// not count against its address.
func TestGatewayManyKeys(t *testing.T) {
	lim := testLimits
	addr, steve := limitedGateway(t, lim)
	keys := []ssh.Signer{signer(t), signer(t), signer(t), signer(t), signer(t), steve}
	for i := 0; i < 3*lim.failures; i++ {
		c, err := ssh.Dial("tcp", addr, &ssh.ClientConfig{
			User: "world.alpha", Auth: []ssh.AuthMethod{ssh.PublicKeys(keys...)},
			HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: 5 * time.Second,
		})
		if err != nil {
			t.Fatalf("try %d: %v", i, err)
		}
		if out, _, _ := run(t, c, "say hi"); out != "hi to steve\n" {
			t.Errorf("%q", out)
		}
		c.Close()
	}
}

// keyFile writes a new private key in OpenSSH's form, and returns where.
func keyFile(t *testing.T, dir, name string) (string, ssh.Signer) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(priv, name)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return path, s
}

// OpenSSH offering five keys that are not on any account, and then the
// right one, gets in, again and again; one with only wrong keys is turned
// away once its address has failed enough; and it cannot sign in with a
// password.
func TestGatewayKeyOfferingWithOpenSSH(t *testing.T) {
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("no ssh")
	}
	dir := t.TempDir()
	ws := &workspace{key: signer(t), seen: make(chan string, 100)}
	var args, wrong []string
	for i := 0; i < 5; i++ {
		path, _ := keyFile(t, dir, fmt.Sprintf("wrong%d", i))
		wrong = append(wrong, "-i", path)
	}
	right, steve := keyFile(t, dir, "right")
	g, _ := unservedGateway(t, ws, ws.key, steve)
	lim := testLimits
	g.limits = &lim
	addr := serve(t, g)
	host, port, _ := net.SplitHostPort(addr)
	args = []string{"-p", port, "-F", "/dev/null", "-o", "IdentitiesOnly=yes", "-o", "IdentityAgent=none", "-o", "StrictHostKeyChecking=no",
		"-o", "UserKnownHostsFile=/dev/null", "-o", "LogLevel=ERROR", "-o", "BatchMode=yes"}
	ssh := func(extra ...string) (string, error) {
		cmd := exec.Command("ssh", append(append(append([]string{}, args...), extra...), "world.alpha@"+host, "say hi")...)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	for i := 0; i < 2*lim.failures; i++ {
		if out, err := ssh(append(wrong, "-i", right)...); err != nil || out != "hi to steve\n" {
			t.Fatalf("try %d: %v %s", i, err, out)
		}
	}
	if out, err := ssh(append(wrong, "-o", "PreferredAuthentications=password,keyboard-interactive")...); err == nil || !strings.Contains(out, "Permission denied (publickey)") {
		t.Errorf("a password: %v %s", err, out)
	}
	for i := 1; i < lim.failures; i++ {
		if out, err := ssh(wrong...); err == nil || !strings.Contains(out, "Permission denied") {
			t.Fatalf("wrong keys: %v %s", err, out)
		}
	}
	if greeted(t, addr) {
		t.Error("let in after failing again and again")
	}
}

// A connection that does not sign in in time is closed.
func TestGatewayHandshakeTimeout(t *testing.T) {
	lim := testLimits
	lim.handshake = 300 * time.Millisecond
	addr, _ := limitedGateway(t, lim)
	c := waitingConn(t, addr)
	start := time.Now()
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Read(make([]byte, 1)); err == nil {
		// The client says nothing, so the gateway has nothing to answer.
		t.Fatal("read something")
	} else if ne, ok := err.(net.Error); ok && ne.Timeout() {
		t.Fatal("not closed")
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("closed after %s", took)
	}
}

// Connections not signed in yet are only taken so many at a time, and one
// that signs in is taken again once they have gone.
func TestGatewayWaitingCap(t *testing.T) {
	lim := testLimits
	lim.failures = 100
	addr, steve := limitedGateway(t, lim)
	first := waitingConn(t, addr)
	waitingConn(t, addr)
	if greeted(t, addr) {
		t.Fatal("a third waiting connection let in")
	}
	first.Close()
	for i := 0; ; i++ {
		c, _, err := connect(t, addr, "world.alpha", steve)
		if err == nil {
			c.Close()
			break
		}
		if i == 50 {
			t.Fatalf("not let in once one had gone: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
