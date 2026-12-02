package api

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sync"
	"time"
)

// A request whose body stops coming, or an answer that whoever asked stops
// taking, would hold what the panel has open for it (a server's files, a
// lock on its uploads) for as long as the connection stays up, which can be
// for ever. Each is given up on once nothing has moved for a while: no limit
// on how long the whole takes, so a large slow one still goes through.

// bodyIdle is how long a request's body may send nothing before it is given
// up on, and answerIdle how long an answer may wait for any of it to be
// taken.
var (
	bodyIdle   = time.Minute
	answerIdle = time.Minute
)

// errBodyStalled is a request's body given up on for sending nothing.
var errBodyStalled = errors.New("the request stopped arriving")

// errStalled is what is said of it: what was sent can be sent again.
var errStalled = &Error{Status: http.StatusRequestTimeout, Code: "stalled", Message: "The upload stopped. Try again."}

// cutShort says what a request whose body ended early is told: one that
// stopped coming can be sent again, and one cut off was not whole.
func cutShort(err error) error {
	if errors.Is(err, errBodyStalled) {
		return errStalled
	}
	return errBadRequest("The part did not arrive whole.")
}

// stallLimits gives up on a request's body, or on its answer, once nothing
// has moved on it for a while.
func stallLimits(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		iw := &idleWriter{ResponseWriter: w, rc: http.NewResponseController(w)}
		if r.Body != nil && r.Body != http.NoBody {
			b := &idleBody{ReadCloser: r.Body, rc: iw.rc}
			// A copy of the request: the server keeps its own body, as it
			// would without this.
			r = r.WithContext(r.Context())
			r.Body = b
			defer b.done()
		}
		next.ServeHTTP(iw, r)
	})
}

// idleBody is a request's body that is given up on once it sends nothing
// for bodyIdle.
type idleBody struct {
	io.ReadCloser
	rc *http.ResponseController
	mu sync.Mutex
	// limited is whether a limit is set on the connection's reads, ended
	// whether the body has, and stalled whether it stopped coming.
	limited, ended, stalled bool
}

func (b *idleBody) Read(p []byte) (int, error) {
	b.mu.Lock()
	if !b.ended {
		b.limited = b.rc.SetReadDeadline(time.Now().Add(bodyIdle)) == nil
	}
	b.mu.Unlock()
	n, err := b.ReadCloser.Read(p)
	if err != nil {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.ended = true
		if errors.Is(err, os.ErrDeadlineExceeded) {
			// The limit is left as it is, passed: what the server then
			// reads of the rest fails at once, and the connection is
			// closed after the answer rather than waited on.
			b.stalled = true
			return n, fmt.Errorf("%w: %w", errBodyStalled, err)
		}
		// All of it, or the connection gone: waited on again with no
		// limit, as the server does for whether whoever asked goes while
		// the answer is made.
		if b.limited {
			_ = b.rc.SetReadDeadline(time.Time{})
			b.limited = false
		}
	}
	return n, err
}

// done is called once the handler is: what is left of a body it did not
// read to the end is read by the server, and that too is given up on once
// nothing comes.
func (b *idleBody) done() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.ended {
		_ = b.rc.SetReadDeadline(time.Now().Add(bodyIdle))
	}
}

// idleWriter is an answer whose every write is given up on once none of it
// has been taken for answerIdle. A limit the handler sets of its own is
// kept, and is all there is between writes.
type idleWriter struct {
	http.ResponseWriter
	rc *http.ResponseController
	// own is the handler's own limit on writes: none if zero.
	own time.Time
}

// during runs fn with a limit on how long it may wait for whoever asked.
func (w *idleWriter) during(fn func() error) error {
	limit := time.Now().Add(answerIdle)
	if !w.own.IsZero() && w.own.Before(limit) {
		limit = w.own
	}
	if w.rc.SetWriteDeadline(limit) != nil {
		return fn()
	}
	err := fn()
	_ = w.rc.SetWriteDeadline(w.own)
	return err
}

func (w *idleWriter) Write(p []byte) (n int, err error) {
	_ = w.during(func() error {
		n, err = w.ResponseWriter.Write(p)
		return err
	})
	return n, err
}

func (w *idleWriter) FlushError() error {
	return w.during(w.rc.Flush)
}

func (w *idleWriter) Flush() { _ = w.FlushError() }

// SetWriteDeadline is a limit of the handler's own, as on a download that
// must end by a time.
func (w *idleWriter) SetWriteDeadline(t time.Time) error {
	w.own = t
	return w.rc.SetWriteDeadline(t)
}

func (w *idleWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return w.rc.Hijack()
}

// Unwrap lets http.ResponseController reach what is underneath.
func (w *idleWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// ctxLock is a lock that is waited for only as long as whoever waits is
// there.
type ctxLock chan struct{}

// lockOf is the lock in locks by key, made on first use.
func lockOf(locks *sync.Map, key string) ctxLock {
	l, _ := locks.LoadOrStore(key, make(ctxLock, 1))
	return l.(ctxLock)
}

// lock takes the lock, or gives up as ctx ends; unlock lets it go.
func (l ctxLock) lock(ctx context.Context) error {
	select {
	case l <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (l ctxLock) unlock() { <-l }
