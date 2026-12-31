//go:build windows && (amd64 || arm64)

package workbench

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"media-vault/asset"
	"media-vault/catalog"
)

func TestTrashRejectsJunctions(t *testing.T) {
	for _, path := range []string{"nested", trashDir} {
		t.Run(path, func(t *testing.T) {
			f, _, root, del, _ := trashSetup(t)
			outside := t.TempDir()
			if path == "nested" {
				outside = filepath.Join(outside, "originals")
				if err := os.Rename(filepath.Join(root, path), outside); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.CommandContext(t.Context(), "cmd.exe", "/d", "/c", "mklink", "/J", path, outside)
			cmd.Dir = root
			if err := cmd.Run(); err != nil {
				t.Skip("junction unavailable")
			}
			f.call(t, 500, "POST", "/api/trash", moveJSON(del))
			kids, err := os.ReadDir(outside)
			if err != nil || len(f.trashItems(t)) != 0 || (path == "nested" && len(kids) != 1) || (path == trashDir && len(kids) != 0) {
				t.Fatal("crossed junction")
			}
		})
	}
}

func TestTrashBusyLinksAndTampering(t *testing.T) {
	f, _, root, del, _ := trashSetup(t)
	file := filepath.FromSlash(del.Path)
	reader, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	f.call(t, 500, "POST", "/api/trash", moveJSON(del))
	reader.Close()
	alias := filepath.Join(root, "alias.png")
	if err := os.Link(file, alias); err != nil {
		t.Fatal(err)
	}
	f.call(t, 500, "POST", "/api/trash", moveJSON(del))
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	row := decode[trashItem](t, f.call(t, 200, "POST", "/api/trash", moveJSON(del)))
	restore := moveJSON(restoreRequest{root, row.ID})
	f.call(t, 400, "POST", "/api/restore", `{"folder":"root","id":"../source"}`)
	f.call(t, 404, "POST", "/api/restore", moveJSON(restoreRequest{t.TempDir(), row.ID}))
	f.call(t, 200, "POST", "/api/folders", `{"action":"preferences","preferences":{"ignore":["nested/"]}}`)
	f.waitFolders(t, "ready")
	f.call(t, 422, "POST", "/api/restore", restore)
	f.call(t, 200, "POST", "/api/folders", `{"action":"preferences","preferences":{"ignore":[]}}`)
	f.waitFolders(t, "ready")
	stored := filepath.Join(root, trashDir, row.ID+".mvtrash")
	if err := os.WriteFile(stored, []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	f.call(t, 409, "POST", "/api/restore", restore)
	if _, err := os.Stat(file); !os.IsNotExist(err) || len(f.trashItems(t)) != 1 {
		t.Fatal("restored changed payload")
	}
}

func TestTrashRestoreRejectsParentJunction(t *testing.T) {
	f, _, root, del, _ := trashSetup(t)
	row := decode[trashItem](t, f.call(t, 200, "POST", "/api/trash", moveJSON(del)))
	outside := t.TempDir()
	if err := os.Remove(filepath.Join(root, "nested")); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "cmd.exe", "/d", "/c", "mklink", "/J", "nested", outside)
	cmd.Dir = root
	if err := cmd.Run(); err != nil {
		t.Skip("junction unavailable")
	}
	f.call(t, 500, "POST", "/api/restore", moveJSON(restoreRequest{root, row.ID}))
	kids, err := os.ReadDir(outside)
	if err != nil || len(kids) != 0 || len(f.trashItems(t)) != 1 {
		t.Fatal("restored through junction")
	}
}

func TestTrashUnverifiedRecoveryBlocksPruning(t *testing.T) {
	f, home, root, del, closeApp := trashSetup(t)
	closeApp()
	s, err := catalog.OpenIndex(filepath.Join(home, asset.RootID(root)+".db"), root)
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.Media("nested/" + name)
	if err != nil {
		t.Fatal(err)
	}
	entry := catalog.TrashEntry{Entry: v.Entry, ID: "11223344556677889900aabbccddeeff", State: "deleting"}
	var p pinnedMove
	defer p.close()
	if err := p.pin(t.Context(), root, &entry, false, true); err != nil {
		t.Fatal(err)
	}
	if err := s.PrepareMove(t.Context(), entry); err != nil {
		t.Fatal(err)
	}
	if err := p.rename(); err != nil {
		t.Fatal(err)
	}
	p.close()
	p = pinnedMove{}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, trashDir, entry.ID+".mvtrash")
	if err := os.Rename(file, file+".offline"); err != nil {
		t.Fatal(err)
	}
	// A new occupant of the same path must not be mistaken for the old file.
	if err := os.WriteFile(filepath.FromSlash(del.Path), []byte("new occupant"), 0600); err != nil {
		t.Fatal(err)
	}
	f, _ = desktopFixture(t, home, nil)
	state := f.waitFolders(t, "error").Folders[0]
	if rows := f.trashItems(t); len(rows) != 1 || !rows[0].Pending || rows[0].ID != entry.ID {
		t.Fatal("hidden recovery record")
	}
	if state.Problem != "move_pending" || state.Count != 1 {
		t.Fatal("lost pending move")
	}
	f.call(t, 503, "POST", "/api/trash", moveJSON(del))
	f.call(t, 423, "PATCH", "/api/asset", moveJSON(map[string]any{"path": del.Path, "sha256": del.Digest, "rating": 2}))
	if err := os.Rename(file+".offline", file); err != nil {
		t.Fatal(err)
	}
	f.manage(t, 200, "scan", root)
	if f.waitFolders(t, "ready").Folders[0].Count != 1 || len(f.trashItems(t)) != 1 {
		t.Fatal("retry lost old or new asset")
	}
	if got, err := os.ReadFile(filepath.FromSlash(del.Path)); err != nil || string(got) != "new occupant" {
		t.Fatal("recovery moved a replacement")
	}
	f.call(t, 409, "POST", "/api/restore", moveJSON(restoreRequest{root, entry.ID}))
}

// Simulate process loss after the intent or rename, before SQLite publication.
func TestTrashRestartRecovery(t *testing.T) {
	for _, state := range []string{"deleting", "restoring"} {
		for _, renamed := range []bool{true, false} {
			title := state + "-before"
			if renamed {
				title = state + "-after"
			}
			t.Run(title, func(t *testing.T) {
				f, home, root, del, closeApp := trashSetup(t)
				if state == "restoring" {
					f.call(t, 200, "POST", "/api/trash", moveJSON(del))
				}
				closeApp()
				db := filepath.Join(home, asset.RootID(root)+".db")
				s, err := catalog.OpenIndex(db, root)
				if err != nil {
					t.Fatal(err)
				}
				entry := catalog.TrashEntry{ID: "00112233445566778899aabbccddeeff"}
				if state == "deleting" {
					v, err := s.Media("nested/" + name)
					if err != nil {
						t.Fatal(err)
					}
					entry.Entry = v.Entry
				} else {
					rows, err := s.Trash(t.Context(), false)
					if err != nil || len(rows) != 1 {
						t.Fatal("lost row")
					}
					entry = rows[0]
				}
				entry.State = state
				var p pinnedMove
				defer p.close()
				if err := p.pin(t.Context(), root, &entry, state == "restoring", true); err != nil {
					t.Fatal(err)
				}
				if err := s.PrepareMove(t.Context(), entry); err != nil {
					t.Fatal(err)
				}
				if renamed {
					if err := p.rename(); err != nil {
						t.Fatal(err)
					}
				}
				p.close()
				p = pinnedMove{}
				if state == "deleting" && renamed {
					// An empty parent can disappear without losing the payload.
					if err := os.Remove(filepath.Join(root, "nested")); err != nil {
						t.Fatal(err)
					}
				}
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
				f, _ = desktopFixture(t, home, nil)
				got := f.waitFolders(t, "ready")
				trash := len(f.trashItems(t))
				if state == "deleting" && renamed {
					f.call(t, 409, "POST", "/api/restore", moveJSON(restoreRequest{root, entry.ID}))
					if err := os.Mkdir(filepath.Join(root, "nested"), 0700); err != nil {
						t.Fatal(err)
					}
					f.call(t, 200, "POST", "/api/restore", moveJSON(restoreRequest{root, entry.ID}))
				}
				if got.Folders[0].Count+trash != 1 || (trash == 1) != ((state == "deleting") == renamed) {
					t.Fatal("recovery mismatched disk")
				}
			})
		}
	}
}
