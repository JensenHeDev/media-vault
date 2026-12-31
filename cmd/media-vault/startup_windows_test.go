//go:build windows && (amd64 || arm64)

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"media-vault/asset"
)

var webviewTimingLine = regexp.MustCompile(`^webview_ms request=\d+ environment=\d+ controller=\d+ navigate=\d+ loaded=\d+$`)

// Opt-in A/B test. Both builds use the same synthetic library and WebView2
// profile. Exclude warm-up runs and alternate which build starts first.
func TestNativeStartupComparison(t *testing.T) {
	before, after := os.Getenv("MEDIA_VAULT_BASELINE_EXE"), os.Getenv("MEDIA_VAULT_TEST_EXE")
	if before == "" || after == "" {
		t.Skip("set both desktop builds for startup measurements")
	}
	assertGUIExecutable(t, before)
	assertGUIExecutable(t, after)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	base, root := t.TempDir(), t.TempDir()
	home := filepath.Join(base, "MediaVault")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	png := generatedPNG(t, "startup benchmark")
	for i := range 800 {
		sub := filepath.Join(root, fmt.Sprintf("set-%d", i/100))
		if i%100 == 0 {
			if err := os.Mkdir(sub, 0700); err != nil {
				t.Fatal(err)
			}
		}
		writeFixture(t, filepath.Join(sub, fmt.Sprintf("sample-%04d.png", i)), png)
	}
	config, _ := json.Marshal(map[string]any{"folders": []string{root}, "watch": false, "startup": true})
	writeFixture(t, filepath.Join(home, "folders.json"), config)
	command := func(bin string, args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Dir = base
		cmd.Env = append(os.Environ(), "LOCALAPPDATA="+base)
		return cmd
	}
	db := filepath.Join(home, asset.RootID(root)+".db")
	if err := command(before, "scan", "-db", db, root).Run(); err != nil {
		t.Fatal(err)
	}
	sample := func(label, bin string) {
		proc := command(bin, "desktop", "-data", home)
		var timing bytes.Buffer
		proc.Stderr = &timing
		proc.Env = append(proc.Env, "MEDIA_VAULT_STARTUP_TIMING=1")
		if err := proc.Start(); err != nil {
			t.Fatal(err)
		}
		var hwnd uintptr
		defer func() {
			if hwnd != 0 {
				user32.NewProc("PostMessageW").Call(hwnd, 0x10, 0, 0)
			} else {
				proc.Process.Kill()
			}
			if err := proc.Wait(); err != nil {
				t.Error("isolated window exit", err)
			}
			// Accept older builds without native timestamps. Only print numeric
			// metrics, never arbitrary stderr from the child.
			if line := strings.TrimSpace(timing.String()); webviewTimingLine.MatchString(line) {
				t.Log(label, line)
			}
		}()
		find := syscall.NewCallback(func(h windows.HWND, _ uintptr) uintptr {
			var pid uint32
			windows.GetWindowThreadProcessId(h, &pid)
			if pid == uint32(proc.Process.Pid) {
				var class [96]uint16
				windows.GetClassName(h, &class[0], int32(len(class)))
				if windows.UTF16ToString(class[:]) == "MediaVault.Workbench" {
					hwnd = uintptr(h)
					return 0
				}
			}
			return 1
		})
		for limit := time.Now().Add(10 * time.Second); time.Now().Before(limit) && ctx.Err() == nil; {
			windows.EnumWindows(find, nil)
			if hwnd != 0 {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if hwnd == 0 {
			t.Fatal("isolated workbench missing")
		}
		// Avoid enabling accessibility during WebView initialization.
		time.Sleep(950 * time.Millisecond)
		out := nativeUI(t, ctx, base, hwnd, `
$grid = (Find-Control 'Id' 'screenMetrics').Current.Name
$scan = (Find-Control 'Id' 'scanMetrics').Current.Name
$null = Find-Control 'Id' 'sort'
$null = Find-Control 'Id' 'more'
$null = Find-Control 'Name' ('查看 ' + $env:VAULT_TEST_ASSET)
Invoke-Control 'manage'
$details = (Find-Control 'Id' 'screenDetails').Current.Name
$null = Find-Control 'Name' '已同步 800 项'
$all = $root.FindAll([Windows.Automation.TreeScope]::Descendants,[Windows.Automation.Condition]::TrueCondition)
$batch = $null
foreach ($element in $all) {
  if ($element.Current.Name -match '首批 (<?[\d.]+ (?:ms|秒))') { $batch = $Matches[1]; break }
}
if (!$batch) { throw 'Missing first batch timing' }
if (!$details.Contains($grid) -or $details -notmatch '^本次启动 · 首屏 [\d.]+ (ms|秒) · 首张预览 [\d.]+ (ms|秒)$' -or
    $scan -notmatch '^扫描 [\d.]+ (ms|秒) · [\d,.]+ 项/秒$') {throw 'Invalid timing measurements'}
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
Write-Output "$details | $scan | 首批 $batch"
`, filepath.Join(root, "set-0", "sample-0000.png"))
		t.Log(label, strings.TrimSpace(out))
	}
	sample("warm-base", before)
	sample("warm-opt", after)
	for i := range 5 {
		if i%2 == 0 {
			sample("base", before)
			sample("opt", after)
		} else {
			sample("opt", after)
			sample("base", before)
		}
	}
}
