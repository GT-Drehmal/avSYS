package sshgw

import (
	"log/slog"
	"net"
	"net/netip"
	"sync"
	"time"
)

// limits are what the gateway allows of connections that have not signed
// in, so that it can face the internet, where scanners knock all day.
type limits struct {
	// handshake is how long a connection has to sign in.
	handshake time.Duration
	// waiting is the most connections not yet signed in at once, and
	// waitingPerAddress the most from one address.
	waiting, waitingPerAddress int
	// failures is how many connections an address may fail to sign in on
	// before it is turned away, and refill how often one more is allowed.
	// Signing in clears an address's failures.
	failures int
	refill   time.Duration
	// addresses is the most addresses remembered.
	addresses int
	// report is how often refusals are summed up in the log.
	report time.Duration
}

var usualLimits = limits{
	handshake:         30 * time.Second,
	waiting:           64,
	waitingPerAddress: 8,
	failures:          10,
	refill:            time.Minute,
	addresses:         10000,
	report:            5 * time.Minute,
}

// addressKey is who a connection is counted against: its IPv4 address, or
// the /64 an IPv6 address is in, since one machine is given a whole /64.
func addressKey(a net.Addr) string {
	ap, err := netip.ParseAddrPort(a.String())
	if err != nil {
		return a.String()
	}
	ip := ap.Addr().Unmap()
	if ip.Is6() {
		return netip.PrefixFrom(ip, 64).Masked().String()
	}
	return ip.String()
}

// door counts connections that have not signed in, and failures to, by
// address.
type door struct {
	lim limits
	now func() time.Time

	mu      sync.Mutex
	waiting int
	addrs   map[string]*address
	// What has happened since the last report.
	failed, turnedAway, blocked int
}

type address struct {
	// tokens are the failures the address may still have, as of at.
	tokens  float64
	at      time.Time
	waiting int
}

func newDoor(lim limits) *door {
	return &door{lim: lim, now: time.Now, addrs: map[string]*address{}}
}

// refilled brings a's tokens up to now.
func (d *door) refilled(a *address, now time.Time) {
	if d.lim.refill > 0 {
		a.tokens += float64(now.Sub(a.at)) / float64(d.lim.refill)
	}
	if a.tokens > float64(d.lim.failures) {
		a.tokens = float64(d.lim.failures)
	}
	a.at = now
}

// enter lets a connection from key in, to sign in, or says no. One let in
// must be followed by left.
func (d *door) enter(key string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	a := d.addrs[key]
	if a != nil {
		d.refilled(a, now)
	}
	if d.waiting >= d.lim.waiting || (a != nil && (a.waiting >= d.lim.waitingPerAddress || a.tokens < 1)) {
		d.turnedAway++
		return false
	}
	if a == nil {
		d.makeRoom()
		a = &address{tokens: float64(d.lim.failures), at: now}
		d.addrs[key] = a
	}
	a.waiting++
	d.waiting++
	return true
}

// left notes that a connection let in has signed in, or failed to.
func (d *door) left(key string, signedIn bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.waiting--
	a := d.addrs[key]
	if a == nil {
		return
	}
	a.waiting--
	d.refilled(a, d.now())
	if signedIn {
		a.tokens = float64(d.lim.failures)
	} else {
		d.failed++
		// Failures from connections let in together do not run up a debt:
		// an address turned away gets its next try within a refill.
		a.tokens = max(a.tokens-1, 0)
		if a.tokens < 1 {
			d.blocked++
		}
	}
	if a.waiting == 0 && a.tokens >= float64(d.lim.failures) {
		delete(d.addrs, key)
	}
}

// makeRoom forgets addresses, when there are as many as are kept, that have
// nothing against them, or failing that any one not waiting to sign in.
func (d *door) makeRoom() {
	if len(d.addrs) < d.lim.addresses {
		return
	}
	now := d.now()
	for k, a := range d.addrs {
		d.refilled(a, now)
		if a.waiting == 0 && a.tokens >= float64(d.lim.failures) {
			delete(d.addrs, k)
		}
	}
	if len(d.addrs) < d.lim.addresses {
		return
	}
	for k, a := range d.addrs {
		if a.waiting == 0 {
			delete(d.addrs, k)
			return
		}
	}
}

// report logs what was refused since the last report, if anything was, as
// one line.
func (d *door) report(log *slog.Logger) {
	d.mu.Lock()
	failed, turnedAway, blocked := d.failed, d.turnedAway, d.blocked
	d.failed, d.turnedAway, d.blocked = 0, 0, 0
	d.mu.Unlock()
	if failed+turnedAway == 0 || log == nil {
		return
	}
	log.Info("ssh connections refused", "failed", failed, "turned_away", turnedAway,
		"blocked", blocked, "over", d.lim.report.String())
}
