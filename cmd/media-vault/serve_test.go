//go:build windows && (amd64 || arm64)

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"media-vault/catalog"
	"media-vault/internal/workbench"
)

func TestRemovedCommands(t *testing.T) {
	root := t.TempDir()
	db := filepath.Join(t.TempDir(), "index.db")
	t.Setenv("LOCALAPPDATA", t.TempDir())
	for _, args := range [][]string{
		{"serve"}, {"serve", "-h"}, {"serve", "-db", db}, {"serve", "-db", db, root},
		{"serve", "-port", "-1", "-db", db, root}, {"serve", "-port", "65536", "-db", db, root},
		{"serve", "-host", "0.0.0.0", "-db", db, root},
		{"desktop", "-web"}, {"desktop", "-no-browser"}, {"desktop", "-web", "-no-browser"},
	} {
		var out bytes.Buffer
		if err := run(t.Context(), args, &out, io.Discard); err == nil || out.Len() != 0 {
			t.Fatal("accepted retired command", args[0])
		}
	}
	if _, err := os.Stat(db); !os.IsNotExist(err) {
		t.Fatal("retired command created a database")
	}
}

// Reuse the executable's CLI database in a private test transport. Neither
// a public serving command nor a way to extract credentials is needed.
func TestExecutableRoundTrip(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	work, root := t.TempDir(), t.TempDir()
	bin := filepath.Join(work, "media-vault.exe")
	build := exec.CommandContext(ctx, "go", "build", "-trimpath", "-ldflags=-s -w -H=windowsgui", "-o", bin, ".")
	build.Env = append(os.Environ(), "GOPROXY=off", "GOSUMDB=off", "GOTOOLCHAIN=local")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	assertGUIExecutable(t, bin)
	// Exercise the installed shell's icon loader on the actual single-file build.
	shell := syscall.NewLazyDLL("shell32.dll")
	extract := shell.NewProc("ExtractIconExW")
	name, err := syscall.UTF16PtrFromString(bin)
	if err != nil {
		t.Fatal(err)
	}
	count, _, _ := extract.Call(uintptr(unsafe.Pointer(name)), ^uintptr(0), 0, 0, 0)
	if count != 1 {
		t.Fatalf("expected one application icon group, got %d", count)
	}
	command := func(args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Dir = work
		cmd.Env = append(os.Environ(), "LOCALAPPDATA="+work)
		return cmd
	}
	data := generatedPNG(t, "山谷 synthetic sunset")
	file := filepath.Join(root, "a.png")
	writeFixture(t, file, data)
	before, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := command("scan", "-db", "index.db", root).Run(); err != nil {
		t.Fatal(err)
	}
	t.Run("RetiredEntrypoints", func(t *testing.T) { testRetiredEntrypoints(t, command, root) })
	db := filepath.Join(work, "index.db")
	if wrong, err := workbench.Open(db, t.TempDir()); err == nil {
		wrong.Close()
		t.Fatal("wrong root accepted")
	}
	app, err := workbench.Open(db, root)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	session := newDesktopSession(ln, 0)
	done := make(chan error, 1)
	go func() { done <- session.serve(ctx, ln, app) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	base := session.page
	checkPrivate(t, ctx, base, "a.png")
	client := &http.Client{Transport: &http.Transport{}, Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()
	call := func(method, path, body string, code int) []byte {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, base+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", session.authorization)
		if method == "PATCH" {
			req.Header.Set("Origin", strings.TrimSuffix(base, "/"))
			req.Header.Set("Content-Type", "application/json")
		}
		if code == 206 {
			req.Header.Set("Range", "bytes=1-11")
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != code {
			t.Fatal(method, path, resp.StatusCode, err)
		}
		return raw
	}
	for _, path := range []string{"", "app.css", "app.js", "view.js", "review.js", "mark.svg", "folders.js", "tree.js", "timing.js"} {
		if len(call("GET", path, "", 200)) == 0 {
			t.Fatal("missing embedded asset", path)
		}
	}
	if piece := call("GET", "api/media?path=a.png", "", 206); !bytes.Equal(piece, data[1:12]) {
		t.Fatal("incorrect range")
	}
	var item struct{ SHA256, Seed, Prompt string }
	if err := json.Unmarshal(call("GET", "api/asset?path=a.png", "", 200), &item); err != nil || item.Seed != "18446744073709551615" || item.Prompt != "山谷 synthetic sunset" {
		t.Fatal("asset detail", err)
	}
	if got := call("GET", "api/workflow?path=a.png", "", 200); !bytes.Equal(got, []byte(`{"nodes":[],"title":"合成"}`)) {
		t.Fatal("workflow export")
	}
	call("PATCH", "api/asset", fmt.Sprintf(`{"path":"a.png","sha256":%q,"tags":["ridge"],"rating":5}`, item.SHA256), 200)
	result, err := command("search", "-db", "index.db", "-tag", "ridge", "-min-rating", "5", "山谷").Output()
	var records []catalog.Record
	if err != nil || json.Unmarshal(result, &records) != nil || len(records) != 1 || records[0].Path != "a.png" {
		t.Fatal("desktop annotations missing in CLI", err)
	}
	after, err := os.Stat(file)
	if err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("source modified")
	}
	if contents, err := os.ReadFile(file); err != nil || !bytes.Equal(contents, data) {
		t.Fatal("source bytes modified")
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 1 {
		t.Fatal("unexpected source writes")
	}
}
