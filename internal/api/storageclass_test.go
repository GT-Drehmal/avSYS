package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	storagev1 "k8s.io/api/storage/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
	"github.com/GT-Drehmal/avSYS/internal/sshgw"
)

// withStorageClasses gives the panel's cluster storage classes: local-path,
// its default, and pool.
func (p *panel) withStorageClasses() {
	p.t.Helper()
	for _, c := range []*storagev1.StorageClass{
		{ObjectMeta: metav1.ObjectMeta{Name: "pool"}, Provisioner: "rancher.io/local-path"},
		{ObjectMeta: metav1.ObjectMeta{Name: "local-path", Annotations: map[string]string{"storageclass.kubernetes.io/is-default-class": "true"}}, Provisioner: "rancher.io/local-path"},
	} {
		if err := p.srv.Client.Create(context.Background(), c); err != nil {
			p.t.Fatal(err)
		}
	}
}

// classOf is the storage class a server's volume is asked for with, or ""
// for none.
func (p *panel) classOf(name string) string {
	p.t.Helper()
	if c := p.server(name).Spec.Storage.StorageClassName; c != nil {
		return *c
	}
	return ""
}

// The instance administrator lists the cluster's storage classes, the
// default marked, and picks one the cluster has for new servers, or none.
func TestTheStorageClassForNewServersIsOneTheClusterHas(t *testing.T) {
	p := newPanel(t)
	p.withStorageClasses()

	if code, _ := p.do("owner", "GET", "/storage-classes", ""); code != http.StatusForbidden {
		t.Errorf("listed for an organization's owner: %d", code)
	}
	if code, _ := p.do("owner", "PATCH", "/panel", `{"storageClass":"pool"}`); code != http.StatusForbidden {
		t.Errorf("set by an organization's owner: %d", code)
	}
	code, got := p.call("root", "GET", "/storage-classes", "")
	raw, _ := json.Marshal(got)
	if code != 200 || string(raw) != `{"classes":[{"default":true,"name":"local-path","provisioner":"rancher.io/local-path"},{"name":"pool","provisioner":"rancher.io/local-path"}],"storageClass":""}` {
		t.Errorf("classes: %d %s", code, raw)
	}

	for _, bad := range []string{`{"storageClass":"nope"}`, `{"storageClass":"Not A Name"}`} {
		if code, _ := p.do("root", "PATCH", "/panel", bad); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", bad, code)
		}
	}
	if code, got := p.call("root", "PATCH", "/panel", `{"storageClass":"pool"}`); code != 200 || got["storageClass"] != "pool" {
		t.Fatalf("set to pool: %d %v", code, got)
	}
	if code, got := p.call("root", "GET", "/panel", ""); code != 200 || got["panel"].(map[string]any)["storageClass"] != "pool" {
		t.Errorf("the panel: %d %v", code, got)
	}
	if code, got := p.call("root", "PATCH", "/panel", `{"storageClass":""}`); code != 200 || got["storageClass"] != "" {
		t.Errorf("back to the cluster's default: %d %v", code, got)
	}
}

// New servers are made on the panel's storage class, however they are made:
// new, imported (made, then given files), copied or made from a snapshot,
// unless they name their own. Servers there already keep theirs.
func TestNewServersAreMadeOnThePanelsStorageClass(t *testing.T) {
	p := newPanel(t)
	p.withStorageClasses()
	// Before it is set: the cluster's default, as always.
	if code, msg := p.do("owner", "POST", "/orgs/alpha/servers", `{"name":"before","spec":{"eula":true,"version":"1.21.4","state":"Stopped"}}`); code != 201 {
		t.Fatalf("made: %d %s", code, msg)
	}
	if c := p.classOf("before"); c != "" {
		t.Errorf("made with no class set: %q", c)
	}
	if code, _ := p.do("root", "PATCH", "/panel", `{"storageClass":"pool"}`); code != 200 {
		t.Fatal(code)
	}
	for _, name := range []string{"world", "before"} {
		if c := p.classOf(name); c != "" {
			t.Errorf("%s, there already, moved to %q", name, c)
		}
	}
	for _, c := range []struct{ name, spec, want string }{
		{"fresh", `{"eula":true,"version":"1.21.4"}`, "pool"},
		{"imported", `{"eula":true,"version":"1.21.4","state":"Stopped"}`, "pool"},
		{"own", `{"eula":true,"version":"1.21.4","storage":{"size":"10Gi","storageClassName":"local-path"}}`, "local-path"},
	} {
		if code, msg := p.do("owner", "POST", "/orgs/alpha/servers", `{"name":"`+c.name+`","spec":`+c.spec+`}`); code != 201 {
			t.Fatalf("%s: %d %s", c.name, code, msg)
		}
		if got := p.classOf(c.name); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}

	// A copy of a server with no class of its own.
	p.srv.Backups.Restic = "true"
	p.srv.Gateway = &sshgw.Gateway{Dialer: dialHeld{dialed: make(chan struct{}, 4)}}
	if code, msg := p.do("owner", "POST", "/orgs/alpha/servers", `{"name":"copy","fromServer":"world"}`); code != 201 {
		t.Fatalf("copy: %d %s", code, msg)
	}
	if got := p.classOf("copy"); got != "pool" {
		t.Errorf("copy: %q, want pool", got)
	}
	if code, msg := p.do("owner", "DELETE", "/orgs/alpha/servers/copy", ""); code != 204 {
		t.Fatalf("deleting the copy: %d %s", code, msg)
	}
	deadline := time.Now().Add(10 * time.Second)
	for p.srv.ops.current("mc-alpha", "world") != nil {
		if time.Now().After(deadline) {
			t.Fatal("the original is still held")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// From snapshots: one of a server with no class takes the panel's, one
	// of a server with its own keeps it.
	id := func(c string) string { return strings.Repeat(c, 8) + "0123456789abcdef" + strings.Repeat(c, 40) }
	spec := func(class *string) avsysv1.MinecraftServerSpec {
		return avsysv1.MinecraftServerSpec{EULA: true, Version: "1.21.4", Loader: avsysv1.LoaderVanilla, Expose: avsysv1.ExposeSpec{Type: avsysv1.ExposeRouter}, Storage: avsysv1.StorageSpec{StorageClassName: class}}
	}
	own := "local-path"
	snap := func(c, host string) map[string]any {
		return map[string]any{"id": id(c), "time": time.Now().Add(-time.Hour), "hostname": host, "tags": []string{"avsys", "trigger=manual"}}
	}
	p.withSnapshots([]map[string]any{snap("a", "plain"), snap("b", "kept")}, map[string]snapshotRecord{
		id("a"): {Format: 1, Org: "alpha", Server: "plain", Spec: spec(nil)},
		id("b"): {Format: 1, Org: "alpha", Server: "kept", Spec: spec(&own)},
	})
	for _, c := range []struct{ name, from, want string }{{"plain", "a", "pool"}, {"kept", "b", "local-path"}} {
		if code, msg := p.do("owner", "POST", "/orgs/alpha/servers", `{"name":"`+c.name+`","fromSnapshot":"`+id(c.from)[:8]+`"}`); code != 201 {
			t.Fatalf("%s: %d %s", c.name, code, msg)
		}
		if got := p.classOf(c.name); got != c.want {
			t.Errorf("from a snapshot of %s: %q, want %q", c.name, got, c.want)
		}
	}

	// Set back to none: new servers are on the cluster's default again.
	if code, _ := p.do("root", "PATCH", "/panel", `{"storageClass":""}`); code != 200 {
		t.Fatal(code)
	}
	if code, msg := p.do("owner", "POST", "/orgs/alpha/servers", `{"name":"after","spec":{"eula":true,"version":"1.21.4"}}`); code != 201 {
		t.Fatalf("made: %d %s", code, msg)
	}
	if c := p.classOf("after"); c != "" {
		t.Errorf("made once set back: %q", c)
	}
	if c := p.classOf("fresh"); c != "pool" {
		t.Errorf("one made before, moved to %q", c)
	}
}
