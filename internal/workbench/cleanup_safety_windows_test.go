//go:build windows && (amd64 || arm64)

package workbench

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
	"media-vault/asset"
	"media-vault/catalog"
)

// Simulate loss of the process before and after unlink, including an
// unrelated occupant arriving before the next startup.
func TestCleanupRestart(t *testing.T) {
	for _, action := range []string{"erase", "purge"} {
		for _, stage := range []string{"before", "after", "replacement"} {
			t.Run(action+"-"+stage, func(t *testing.T) {
				f, home, root, d, closeApp := trashSetup(t)
				path := filepath.FromSlash(d.Path)
				var entry catalog.TrashEntry
				if action == "purge" {
					row := decode[trashItem](t, f.call(t, 200, "POST", "/api/trash", moveJSON(d)))
					path = filepath.Join(root, trashDir, row.ID+".mvtrash")
				}
				closeApp()
				store, err := catalog.OpenIndex(filepath.Join(home, asset.RootID(root)+".db"), root)
				if err != nil {
					t.Fatal(err)
				}
				if action == "erase" {
					v, err := store.Media("nested/" + name)
					if err != nil {
						t.Fatal(err)
					}
					entry = catalog.TrashEntry{Entry: v.Entry, ID: "0123456789abcdef0123456789abcdef"}
				} else {
					rows, err := store.Trash(t.Context(), false)
					if err != nil || len(rows) != 1 {
						t.Fatal("missing trash row")
					}
					entry = rows[0]
				}
				entry.State = action
				var p pinnedMove
				if err := p.pin(t.Context(), root, &entry, action == "purge", false); err != nil {
					t.Fatal(err)
				}
				if err := store.PreparePurge(t.Context(), entry); err != nil {
					t.Fatal(err)
				}
				if stage != "before" {
					if err := p.erase(); err != nil {
						t.Fatal(err)
					}
				}
				p.close()
				if err := store.Close(); err != nil {
					t.Fatal(err)
				}
				if stage == "replacement" {
					if err := os.WriteFile(path, []byte("new occupant"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				f, _ = desktopFixture(t, home, nil)
				if stage == "replacement" {
					f.waitFolders(t, "error")
					if got := f.trashItems(t); len(got) != 1 || !got[0].Pending || got[0].Operation != action {
						t.Fatal("ambiguous entry not quarantined")
					}
					if data, err := os.ReadFile(path); err != nil || string(data) != "new occupant" {
						t.Fatal("recovery touched new occupant")
					}
					return
				}
				f.waitFolders(t, "ready")
				live, trash := len(f.galleryItems(t, "")), len(f.trashItems(t))
				_, err = os.Stat(path)
				if stage == "before" {
					if err != nil || live+trash != 1 || (action == "erase") != (live == 1) {
						t.Fatal("replayed deletion")
					}
				} else if !errors.Is(err, os.ErrNotExist) || live+trash != 0 {
					t.Fatal("stale index after deletion")
				}
			})
		}
	}
}

func TestCleanupSpace(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	root := t.TempDir()
	path := filepath.Join(root, "allocated.mp4")
	data := make([]byte, 32<<20)
	if _, err := rand.Read(data); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	f, _ := desktopFixture(t, t.TempDir(), nil)
	f.call(t, 200, "POST", "/api/folders", `{"action":"preferences","preferences":{}}`)
	f.manage(t, 200, "add", root)
	f.waitFolders(t, "ready")
	v := f.galleryItems(t, "")[0]
	volume, err := windows.UTF16PtrFromString(root)
	if err != nil {
		t.Fatal(err)
	}
	free := func() int64 {
		var n uint64
		if err := windows.GetDiskFreeSpaceEx(volume, &n, nil, nil); err != nil {
			t.Fatal(err)
		}
		return int64(n)
	}
	q := cleanupRequest{Action: "erase", Items: []cleanupTarget{{File: &deleteRequest{v.Path, v.Digest, &v.Size, v.MTimeNS}}}}
	before := free()
	res := batchCall(t, f, q)[0]
	delta := free() - before
	if res.Row == nil || res.Row.Size != int64(len(data)) {
		t.Fatalf("failed erase: %s", res.Error)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) || len(f.trashItems(t)) != 0 {
		t.Fatal("still allocated")
	}
	// Other processes can change free space on the same volume.
	t.Logf("synthetic bytes=%d, observed available bytes delta=%+d", len(data), delta)
}

func TestCleanupSafety(t *testing.T) {
	for i := 0; i < 4; i++ {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			f, _, root, d, _ := trashSetup(t)
			path := filepath.FromSlash(d.Path)
			stat, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			switch i {
			case 0:
				if err := os.Link(path, filepath.Join(root, "link.png")); err != nil {
					t.Fatal(err)
				}
			case 1:
				if err := os.WriteFile(path, make([]byte, stat.Size()), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(path, stat.ModTime(), stat.ModTime()); err != nil {
					t.Fatal(err)
				}
			case 2:
				if err := os.Chmod(path, 0400); err != nil {
					t.Fatal(err)
				}
				defer os.Chmod(path, 0600)
			case 3:
				d.Path = prefix(root) + "../" + name
			}
			q := cleanupRequest{Action: "erase", Items: []cleanupTarget{{File: &d}}}
			if batchCall(t, f, q)[0].Row != nil {
				t.Fatal("unsafe deletion")
			}
			if _, err := os.Stat(path); err != nil || len(f.galleryItems(t, "")) != 1 {
				t.Fatal("lost file or index")
			}
		})
	}
}
