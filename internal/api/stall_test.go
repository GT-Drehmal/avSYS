package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

// quickStalls makes the panel give up on requests and answers that stop
// moving after a moment, for the test.
func quickStalls(t *testing.T) {
	t.Helper()
	body, answer := bodyIdle, answerIdle
	bodyIdle, answerIdle = 300*time.Millisecond, 300*time.Millisecond
	t.Cleanup(func() { bodyIdle, answerIdle = body, answer })
}

// stalledPart sends a part of an import that says it is length long, and
// sends only some of it, then nothing more, as a browser whose upload stalled
// does, keeping the connection open; it says what the panel answered.
func stalledPart(t *testing.T, ts *httptest.Server, p *panel, query string, length int, some []byte) (int, map[string]any) {
	t.Helper()
	conn, err := net.Dial("tcp", ts.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	head := fmt.Sprintf("PUT /api/v1/orgs/alpha/servers/world/import/upload?%s HTTP/1.1\r\nHost: panel\r\nAuthorization: Bearer %s\r\nContent-Length: %d\r\n\r\n", query, p.tokens["admin"], length)
	if _, err := conn.Write(append([]byte(head), some...)); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(20 * time.Second))
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

// sendPart sends a part of an import as the admin, over a real connection,
// and says what the panel answered.
func sendPart(t *testing.T, ts *httptest.Server, p *panel, query string, body io.Reader, length int) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequest("PUT", ts.URL+"/api/v1/orgs/alpha/servers/world/import/upload?"+query, body)
	if err != nil {
		t.Fatal(err)
	}
	req.ContentLength = int64(length)
	req.Header.Set("Authorization", "Bearer "+p.tokens["admin"])
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

// appendingFiles is files in memory that are added to at their end when
// opened to be, as a workspace's are.
func appendingFiles() sftp.Handlers {
	h := sftp.InMemHandler()
	h.FilePut = appending{h.FilePut, h.FileList}
	return h
}

type appending struct {
	sftp.FileWriter
	list sftp.FileLister
}

func (a appending) Filewrite(r *sftp.Request) (io.WriterAt, error) {
	var end int64
	if r.Pflags().Append {
		if l, err := a.list.Filelist(sftp.NewRequest("Stat", r.Filepath)); err == nil {
			fi := make([]os.FileInfo, 1)
			if n, _ := l.ListAt(fi, 0); n == 1 {
				end = fi[0].Size()
			}
		}
	}
	w, err := a.FileWriter.Filewrite(r)
	if err != nil {
		return nil, err
	}
	return atEnd{w, end}, nil
}

type atEnd struct {
	io.WriterAt
	end int64
}

func (a atEnd) WriteAt(p []byte, off int64) (int, error) { return a.WriterAt.WriteAt(p, a.end+off) }

// A part of an import whose body stops arriving is given up on once nothing
// has come for a while, however long it was moving before: it is said to have
// stopped, what of it was written is taken off again, the upload is not held,
// and the part sent again goes on from where the last whole one ended.
func TestImportPartThatStopsArrivingIsGivenUp(t *testing.T) {
	quickStalls(t)
	p := newPanel(t)
	sc := filesFrom(t, p, appendingFiles())
	ts := httptest.NewServer(p.h)
	t.Cleanup(ts.Close)
	const name = "stalled0123456789ab"
	first := bytes.Repeat([]byte("a"), 50)
	if code, out := sendPart(t, ts, p, "upload="+name+"&offset=0&length=50", bytes.NewReader(first), 50); code != http.StatusOK || out["received"] != float64(50) {
		t.Fatalf("the first part: %d %v", code, out)
	}

	started := time.Now()
	code, out := stalledPart(t, ts, p, "upload="+name+"&offset=50&length=50", 50, bytes.Repeat([]byte("b"), 10))
	took := time.Since(started)
	if code != http.StatusRequestTimeout || out["code"] != "stalled" {
		t.Fatalf("a part that stopped arriving: %d %v", code, out)
	}
	if out["message"] != "The upload stopped. Try again." {
		t.Errorf("said %q", out["message"])
	}
	if took > 5*time.Second {
		t.Errorf("given up on after %s", took)
	}
	if fi, err := sc.Stat(importUpload); err != nil || fi.Size() != 50 {
		t.Fatalf("what is kept after it: %v %v", fi, err)
	}

	// Asked how far it got, then sent again: not held up by the one that
	// stalled.
	req := httptest.NewRequest("GET", "/api/v1/orgs/alpha/servers/world/import/upload?upload="+name, nil)
	req.Header.Set("Authorization", "Bearer "+p.tokens["admin"])
	rec := httptest.NewRecorder()
	p.h.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), `"received":50`) {
		t.Fatalf("asked how far it got: %d %s", rec.Code, rec.Body)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if code, out := sendPart(t, ts, p, "upload="+name+"&offset=50&length=50", bytes.NewReader(bytes.Repeat([]byte("c"), 50)), 50); code != http.StatusOK || out["received"] != float64(100) {
			t.Errorf("sent again: %d %v", code, out)
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the part sent again waited on the one that stalled")
	}
	if got := read(t, sc, importUpload); got != strings.Repeat("a", 50)+strings.Repeat("c", 50) {
		t.Errorf("the upload is %q", got)
	}
}

// A part waiting for another of the same server's to be written is let go
// as soon as whoever sent it goes: it holds nothing.
func TestImportPartWaitingIsLetGoWhenItsSenderGoes(t *testing.T) {
	p := newPanel(t)
	filesFrom(t, p, sftp.InMemHandler())
	lock := lockOf(&uploadLocks, p.srv.Namespace("alpha")+"/world")
	if err := lock.lock(t.Context()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	req := httptest.NewRequestWithContext(ctx, "PUT", "/api/v1/orgs/alpha/servers/world/import/upload?upload=waiting0123456789ab&offset=0", strings.NewReader("part"))
	req.Header.Set("Authorization", "Bearer "+p.tokens["admin"])
	done := make(chan struct{})
	go func() {
		p.h.ServeHTTP(httptest.NewRecorder(), req)
		close(done)
	}()
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a part whose sender went kept waiting")
	}
	lock.unlock()
	// The lock is free again: a part is written.
	if code, _ := p.do("admin", "PUT", "/orgs/alpha/servers/world/import/upload?upload=after0123456789abcd&offset=0", "part"); code != http.StatusOK {
		t.Errorf("a part after: %d", code)
	}
}

// bigSize is how large the file is that a download is made of: more than a
// connection holds on its way.
const bigSize = 64 << 20

// counting is a server's files that hold a large file, big.bin, and count
// how many times it is open.
func counting(open *atomic.Int32) sftp.Handlers {
	h := sftp.InMemHandler()
	h.FileGet = countedGet{h.FileGet, open}
	h.FileList = bigLister{h.FileList}
	return h
}

func isBig(r *sftp.Request) bool { return r.Filepath == dataRoot+"/big.bin" }

type countedGet struct {
	sftp.FileReader
	open *atomic.Int32
}

func (c countedGet) Fileread(r *sftp.Request) (io.ReaderAt, error) {
	if !isBig(r) {
		return c.FileReader.Fileread(r)
	}
	c.open.Add(1)
	return &countedFile{open: c.open}, nil
}

// countedFile is big.bin open: all of it z.
type countedFile struct {
	open   *atomic.Int32
	closed atomic.Bool
}

func (f *countedFile) ReadAt(p []byte, off int64) (int, error) {
	if off >= bigSize {
		return 0, io.EOF
	}
	n := copy(p, bytes.Repeat([]byte("z"), int(min(int64(len(p)), bigSize-off))))
	if off+int64(n) >= bigSize {
		return n, io.EOF
	}
	return n, nil
}

func (f *countedFile) Close() error {
	if f.closed.CompareAndSwap(false, true) {
		f.open.Add(-1)
	}
	return nil
}

// bigLister says big.bin is there, as large as it is.
type bigLister struct{ sftp.FileLister }

func (b bigLister) Filelist(r *sftp.Request) (sftp.ListerAt, error) {
	if !isBig(r) || r.Method != "Stat" {
		return b.FileLister.Filelist(r)
	}
	return listed{bigInfo{}}, nil
}

type listed []os.FileInfo

func (l listed) ListAt(to []os.FileInfo, off int64) (int, error) {
	if off >= int64(len(l)) {
		return 0, io.EOF
	}
	n := copy(to, l[off:])
	if n < len(to) {
		return n, io.EOF
	}
	return n, nil
}

type bigInfo struct{}

func (bigInfo) Name() string       { return "big.bin" }
func (bigInfo) Size() int64        { return bigSize }
func (bigInfo) Mode() os.FileMode  { return 0o644 }
func (bigInfo) ModTime() time.Time { return time.Unix(0, 0) }
func (bigInfo) IsDir() bool        { return false }
func (bigInfo) Sys() any           { return nil }

// A download whose browser stops taking it is given up on, and the file it
// was read from closed, rather than held open for as long as the connection
// stays up.
func TestDownloadThatIsNotTakenIsGivenUp(t *testing.T) {
	quickStalls(t)
	p := newPanel(t)
	var open atomic.Int32
	filesFrom(t, p, counting(&open))
	ts := httptest.NewServer(p.h)
	t.Cleanup(ts.Close)

	conn, err := net.Dial("tcp", ts.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if tcp, ok := conn.(*net.TCPConn); ok {
		_ = tcp.SetReadBuffer(4 << 10)
	}
	// Asked for, and never read.
	_, err = io.WriteString(conn, "GET /api/v1/orgs/alpha/servers/world/files/content?path=/big.bin&download HTTP/1.1\r\nHost: panel\r\nAuthorization: Bearer "+p.tokens["operator"]+"\r\n\r\n")
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) && open.Load() == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if open.Load() == 0 {
		t.Fatal("the file was never opened")
	}
	for time.Now().Before(deadline) && open.Load() != 0 {
		time.Sleep(20 * time.Millisecond)
	}
	if open.Load() != 0 {
		t.Fatal("the file is still open for a download nobody takes")
	}
}
