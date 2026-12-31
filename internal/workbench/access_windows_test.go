//go:build windows && (amd64 || arm64)

package workbench

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"media-vault/catalog"
	"media-vault/scanner"
)

// Deny only read-data/list-directory on a synthetic file or folder. The
// temporary owner still controls its ACL, including cleanup on test failure.
func denyRead(t *testing.T, path string) func() {
	t.Helper()
	if err := exec.Command("icacls.exe", path, "/deny", "*S-1-1-0:(RD)").Run(); err != nil {
		t.Fatal("could not set synthetic ACL", err)
	}
	active := true
	restore := func() {
		t.Helper()
		if active {
			if err := exec.Command("icacls.exe", path, "/remove:d", "*S-1-1-0").Run(); err != nil {
				t.Fatal("could not restore synthetic ACL", err)
			}
			active = false
		}
	}
	t.Cleanup(restore)
	return restore
}

func TestPermissionScanAndRecovery(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	data := mediaFolder(t, root)
	private := filepath.Join(root, "blocked")
	mediaFolder(t, private)
	locked := filepath.Join(root, "locked.png")
	if err := os.WriteFile(locked, data, 0600); err != nil {
		t.Fatal(err)
	}
	restoreDir, restoreFile := denyRead(t, private), denyRead(t, locked)
	f, closeApp := desktopFixture(t, home, nil)
	f.call(t, 200, "POST", "/api/folders", `{"action":"preferences","preferences":{"startup":false,"watch":false}}`)
	f.manage(t, 200, "add", root)
	status := f.waitFolders(t, "ready").Folders[0]
	r := status.Skipped
	if status.Count != 1 || r == nil || r.DeniedDirs != 1 || r.DeniedFiles != 1 ||
		len(r.Warnings) != 2 || r.Warnings[0] != (scanner.Warning{Path: "blocked", Directory: true, Reason: scanner.PermissionDenied}) ||
		r.Warnings[1] != (scanner.Warning{Path: "locked.png", Reason: scanner.PermissionDenied}) {
		t.Fatalf("partial scan count=%d report=%+v", status.Count, r)
	}
	closeApp()
	f, _ = desktopFixture(t, home, nil)
	if saved := f.waitFolders(t, "ready").Folders[0]; saved.Count != 1 || saved.Skipped == nil || saved.Skipped.DeniedDirs != 1 {
		t.Fatal("lost report on restart without scan")
	}
	scan := func(state string) folderStatus {
		f.manage(t, 200, "scan", root)
		return f.waitFolders(t, state).Folders[0]
	}
	restoreDir()
	restoreFile()
	if got := scan("ready"); got.Count != 3 || got.Skipped != nil {
		t.Fatal("permissions restored but warning not cleared")
	}
	path := prefix(root) + "blocked/nested/" + name
	current := decode[item](t, f.call(t, 200, "GET", "/api/asset?path="+url.QueryEscape(path), ""))
	patch, _ := json.Marshal(map[string]any{"path": path, "sha256": current.Digest, "rating": 4})
	f.call(t, http.StatusOK, "PATCH", "/api/asset", string(patch))
	restoreDir, restoreFile = denyRead(t, private), denyRead(t, locked)
	if got := scan("ready"); got.Count != 3 || got.Skipped == nil || got.Skipped.Retained != 2 {
		t.Fatalf("inaccessible cached items count=%d report=%+v", got.Count, got.Skipped)
	}
	restoreDir()
	restoreFile()
	restoreRoot := denyRead(t, root)
	if got := scan("offline"); got.Count != 3 || got.Problem != "root_denied" {
		t.Fatal("inaccessible root should preserve the previous revision", got.Count, got.Problem)
	}
	restoreRoot()
	if got := scan("ready"); got.Count != 3 || got.Skipped != nil || got.Problem != "" {
		t.Fatal("root did not recover")
	}
	page := decode[struct{ Items []item }](t, f.call(t, 200, "GET", "/api/assets?rating=4", ""))
	if len(page.Items) != 1 || page.Items[0].Path != path {
		t.Fatal("annotation lost on a skipped subtree")
	}
}

func TestMixedTreeRefresh(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"A/sub", "A2", "empty", "tools/bin"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{"one.png", "A/still.jpg", "A/sub/movie.mp4", "A2/other.raw", "tools/bin/tool.exe"} {
		if err := os.WriteFile(filepath.Join(root, file), []byte("synthetic"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", "")
	f, _ := desktopFixture(t, t.TempDir(), nil)
	f.call(t, 200, "POST", "/api/folders", `{"action":"preferences","preferences":{}}`)
	f.manage(t, 200, "add", root)
	f.waitFolders(t, "ready")
	tree := func() map[string]catalog.DirectoryCount {
		return decode[[]treeRoot](t, f.call(t, 200, "GET", "/api/tree", ""))[0].Counts
	}
	counts := tree()
	if len(counts) != 4 || counts[""] != (catalog.DirectoryCount{Total: 4, Images: 3, Videos: 1}) ||
		counts["A"] != (catalog.DirectoryCount{Total: 2, Images: 1, Videos: 1}) ||
		counts["A/sub"].Videos != 1 || counts["A2"].Images != 1 {
		t.Fatal(counts)
	}
	for query, want := range map[string]int{"": 4, "&dir=A": 2, "&dir=A&kind=video": 1, "&dir=A%2Fsub": 1, "&dir=tools": 0} {
		page := decode[struct{ Items []item }](t, f.call(t, 200, "GET", "/api/assets?folder="+url.QueryEscape(root)+query, ""))
		if len(page.Items) != want {
			t.Fatal(query, len(page.Items))
		}
	}
	if err := os.Remove(filepath.Join(root, "A/sub/movie.mp4")); err != nil {
		t.Fatal(err)
	}
	f.manage(t, 200, "scan", root)
	f.waitFolders(t, "ready")
	if got := tree(); len(got) != 3 || got["A"].Videos != 0 || got[""].Total != 3 {
		t.Fatal("stale directory cache", got)
	}
}
