package daemon

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"testing"
	"time"

	"noxmox/internal/store"
)

// The link goes while the LUN is away and the LUN only answers later: the
// first attempt must leave things alone and a later one must restore the
// link. Looking only once left a lab pool offline for days.
func TestEnsureLink(t *testing.T) {
	dir, err := os.MkdirTemp(".", "ltest-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	if dir, err = filepath.Abs(dir); err != nil {
		t.Fatal(err)
	}
	img := filepath.Join(dir, "sdx")
	if err := os.WriteFile(img, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(img, 2<<30); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "by-id")
	if err := os.Symlink(img, link); err != nil {
		t.Fatal(err)
	}
	dev, err := store.OpenDevice(link)
	if err != nil {
		t.Skipf("O_DIRECT not supported here: %v", err)
	}
	defer dev.Close()
	pool, err := store.Format(dev, 16*store.MiB, 8)
	if err != nil {
		t.Fatal(err)
	}

	old := sysBlock
	sysBlock = filepath.Join(dir, "sys")
	defer func() { sysBlock = old }()
	uevent := filepath.Join(sysBlock, "sdx", "uevent")
	if err := os.MkdirAll(filepath.Dir(uevent), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(uevent, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	asked := func() bool { b, _ := os.ReadFile(uevent); return string(b) == "change" }

	d := &Daemon{cfg: Config{Device: link}, pool: pool, lg: log.New(io.Discard, "", 0)}

	// Away: the link is gone and the node does not read as the pool
	// (its size is off, which store.Open refuses).
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(img, 1<<30); err != nil {
		t.Fatal(err)
	}
	d.ensureLink()
	if asked() || !d.linkGone.Load() {
		t.Fatal("acted on a LUN that is away")
	}

	// Back: the same handle's node carries the pool again.
	if err := os.Truncate(img, 2<<30); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { // udev
		defer close(done)
		for i := 0; i < 100 && !asked(); i++ {
			time.Sleep(20 * time.Millisecond)
		}
		if asked() {
			_ = os.Symlink(img, link)
		}
	}()
	d.ensureLink()
	<-done
	if _, err := os.Stat(link); err != nil || d.linkGone.Load() {
		t.Fatalf("link not restored: %v", err)
	}
}
