//go:build windows && (amd64 || arm64)

package main

import (
	"bytes"
	"context"
	"debug/pe"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The subsystem is selected before main runs. Hiding a console afterwards
// is too late to prevent a flash when Explorer launches the application.
func assertGUIExecutable(t *testing.T, bin string) {
	t.Helper()
	f, err := pe.Open(bin)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	header, ok := f.OptionalHeader.(*pe.OptionalHeader64)
	if !ok || header.Subsystem != pe.IMAGE_SUBSYSTEM_WINDOWS_GUI {
		t.Fatal("release executable must use the Windows GUI subsystem")
	}
}

// The native smoke test places copies of this test executable on the
// isolated app's PATH. Hold both video workers until UI Automation has
// opened a pending original, independently of machine or disk speed.
func TestMain(m *testing.M) {
	if gate := os.Getenv("MEDIA_VAULT_NATIVE_GATE"); gate != "" {
		switch filepath.Base(os.Args[0]) {
		case "ffmpeg", "ffprobe", "ffmpeg.exe", "ffprobe.exe":
			for end := time.Now().Add(20 * time.Second); time.Now().Before(end); {
				if _, err := os.Stat(gate); err == nil {
					break
				}
				time.Sleep(40 * time.Millisecond)
			}
			os.Exit(1)
		}
	}
	os.Exit(m.Run())
}

// Opt in only on an interactive Windows desktop. The process runs the built
// executable with no arguments, isolated from the user's real library.
func TestNativeDesktop(t *testing.T) {
	bin := os.Getenv("MEDIA_VAULT_TEST_EXE")
	if bin == "" {
		t.Skip("set MEDIA_VAULT_TEST_EXE to run visible desktop checks")
	}
	bin, err := filepath.Abs(bin)
	if err != nil {
		t.Fatal(err)
	}
	assertGUIExecutable(t, bin)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
	defer cancel()
	base := t.TempDir()
	home := filepath.Join(base, "MediaVault")
	root := t.TempDir()
	file := filepath.Join(root, "smoke.png")
	original := generatedPNG(t, "desktop smoke")
	writeFixture(t, file, original)
	config, _ := json.Marshal(map[string]any{"browser": true, "folders": []string{root}, "watch": false})
	var videoTools string
	command := func(args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Dir = base
		cmd.Env = append(os.Environ(), "LOCALAPPDATA="+base)
		if videoTools != "" {
			cmd.Env = append(cmd.Env, "PATH="+videoTools+string(os.PathListSeparator)+os.Getenv("PATH"),
				"MEDIA_VAULT_NATIVE_GATE="+filepath.Join(base, "release"))
		}
		// Do not mask a console-subsystem regression with CREATE_NO_WINDOW.
		return cmd
	}
	if err := command("scan", "-db", "index.db", root).Run(); err != nil {
		t.Fatal(err)
	}
	testRetiredEntrypoints(t, command, root)
	videoTools = t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ffprobe.exe", "ffmpeg.exe"} {
		dest := filepath.Join(videoTools, name)
		if err := os.Link(self, dest); err != nil {
			raw, err := os.ReadFile(self)
			if err != nil {
				t.Fatal(err)
			}
			writeFixture(t, dest, raw)
		}
	}
	stamp := time.Unix(1700000000, 0)
	if err := os.Chtimes(file, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"first.mp4", "second.mp4"} {
		writeFixture(t, filepath.Join(root, name), []byte(name))
	}
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(home, "folders.json"), config)
	wait := func(reason string, check func() bool) {
		t.Helper()
		for end := time.Now().Add(18 * time.Second); time.Now().Before(end) && ctx.Err() == nil; {
			if check() {
				return
			}
			time.Sleep(60 * time.Millisecond)
		}
		t.Fatal("timed out waiting for", reason)
	}
	var proc *exec.Cmd
	var addr string
	var hwnd uintptr
	defer func() {
		if proc != nil && proc.Process != nil && proc.ProcessState == nil {
			user32.NewProc("PostMessageW").Call(hwnd, 0x10, 0, 0)
			done := make(chan struct{})
			go func() { proc.Wait(); close(done) }()
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				proc.Process.Kill()
				<-done
			}
		}
	}()
	visible := func() bool { v, _, _ := user32.NewProc("IsWindowVisible").Call(hwnd); return v != 0 }
	start := func(class string, args ...string) {
		t.Helper()
		proc = command(args...)
		if err := proc.Start(); err != nil {
			t.Fatal(err)
		}
		hwnd = 0
		pid := uint32(proc.Process.Pid)
		find := syscall.NewCallback(func(h windows.HWND, _ uintptr) uintptr {
			var id uint32
			windows.GetWindowThreadProcessId(h, &id)
			if id == pid {
				var buf [128]uint16
				windows.GetClassName(h, &buf[0], int32(len(buf)))
				if windows.UTF16ToString(buf[:]) == class {
					hwnd = uintptr(h)
					return 0
				}
			}
			return 1
		})
		wait(class, func() bool { windows.EnumWindows(find, nil); return hwnd != 0 && visible() })
	}
	stop := func() {
		t.Helper()
		if err := proc.Wait(); err != nil {
			t.Fatal(err)
		}
		if c, err := net.DialTimeout("tcp4", addr, time.Second); err == nil {
			c.Close()
			t.Fatal("listener still reachable after exit")
		}
		if _, err := os.Stat(filepath.Join(home, "desktop.port")); !os.IsNotExist(err) {
			t.Fatal("published port")
		}
	}
	again := func(args ...string) {
		t.Helper()
		out, err := command(args...).Output()
		if err != nil || len(out) != 0 {
			t.Fatal("second process did not exit silently", err)
		}
	}
	const class = "MediaVault.Workbench"
	start(class)
	addr = nativeListener(t, ctx, proc.Process.Pid)
	if addr == "" {
		t.Fatal("missing private transport")
	}
	checkPrivate(t, ctx, "http://"+addr+"/", filepath.ToSlash(file))
	again("desktop", "-data", home)
	if !visible() {
		t.Fatal("second launch replaced visible window")
	}
	nativeUI(t, ctx, base, hwnd, `
$first = (Find-Control 'Id' 'screenMetrics').Current.Name
if ($first -notmatch '^首屏 .*\d') { throw 'Missing first grid measurement' }
$tile = Find-Control 'Name' ('查看 ' + $env:VAULT_TEST_ASSET)
$tile.GetCurrentPattern([Windows.Automation.InvokePattern]::Pattern).Invoke()
$null = Find-Control 'Name' '查看大图'
$null = Find-Control 'Name' '正在补全信息'
$live = (Find-Control 'Id' 'scanMetrics').Current.Name
if ($live -notmatch '扫描 .*项/秒') { throw 'Missing live scan metrics' }
[IO.File]::WriteAllText((Join-Path $env:LOCALAPPDATA 'release'), 'continue')
$null = Find-Control 'Name' '导出 Workflow JSON'
$star = Find-Control 'Name' '4 星，再次点击清除'
$star.GetCurrentPattern([Windows.Automation.TogglePattern]::Pattern).Toggle()
$save = Find-Control 'Name' '保存标注'
$save.GetCurrentPattern([Windows.Automation.InvokePattern]::Pattern).Invoke()
$null = Find-Control 'Name' '标注已保存到本地索引'
Invoke-Control 'closeDrawer'
$null = Find-Control 'Id' 'sort'
Invoke-Control 'manage'
$screen = (Find-Control 'Id' 'screenDetails').Current.Name
if (!$screen.Contains($first) -or !$screen.Contains('首张预览')) { throw 'Missing first preview or unstable grid measurement' }
$edit = Find-Control 'Id' 'editRules'
$expand = $null
if ($edit.TryGetCurrentPattern([Windows.Automation.ExpandCollapsePattern]::Pattern, [ref]$expand)) {
  $expand.Expand()
} else { Invoke-Control 'editRules' }
$rules = Find-Control 'Id' 'ignoreRules'
$values = $rules.GetCurrentPattern([Windows.Automation.ValuePattern]::Pattern)
if (!$values.Current.Value.Contains('node_modules/')) { throw 'Missing default rules' }
$values.SetValue($values.Current.Value + [Environment]::NewLine + 'synthetic-ignore/')
Invoke-Control 'saveRules'
$null = Find-Control 'Name' '规则已保存，正在更新媒体库。'
Invoke-Control 'background'
`, file)
	wait("hidden HWND", func() bool { return !visible() })
	again()
	wait("restored HWND", visible)
	if nativeListener(t, ctx, proc.Process.Pid) != addr {
		t.Fatal("transport changed on restore")
	}
	var bounds windowRect
	user32.NewProc("GetWindowRect").Call(hwnd, uintptr(unsafe.Pointer(&bounds)))
	showWindow.Call(hwnd, 3)
	zoomed := func() bool { z, _, _ := isZoomed.Call(hwnd); return z != 0 }
	wait("maximized window", zoomed)
	user32.NewProc("PostMessageW").Call(hwnd, 0x10, 0, 0)
	stop()
	data, err := os.ReadFile(filepath.Join(home, "window.json"))
	var saved windowState
	if err != nil || json.Unmarshal(data, &saved) != nil || !saved.Maximized || saved.Bounds != bounds {
		t.Fatalf("bad saved placement %s, expected normal bounds %+v", data, bounds)
	}
	start(class, "desktop")
	addr = nativeListener(t, ctx, proc.Process.Pid)
	wait("restored maximized window", zoomed)
	showWindow.Call(hwnd, 9)
	wait("restored normal bounds", func() bool {
		var actual windowRect
		user32.NewProc("GetWindowRect").Call(hwnd, uintptr(unsafe.Pointer(&actual)))
		return !zoomed() && actual == bounds
	})
	nativeUI(t, ctx, base, hwnd, `
Invoke-Control 'manage'
Invoke-Control 'quit'
Invoke-Control 'acceptAction'
`, "")
	stop()
	if got, err := os.ReadFile(file); err != nil || !bytes.Equal(got, original) {
		t.Fatal("source changed")
	}

	// A real MessageBox must appear only after teardown. Read its text and
	// dismiss only the dialog owned by this test process.
	checkDialog := func(want string, args ...string) {
		t.Helper()
		start("#32770", args...)
		msg := dialogMessage(hwnd)
		if !strings.Contains(msg, want) || strings.Contains(msg, "http://") || strings.Contains(msg, "浏览器") {
			t.Fatalf("missing desktop-only recovery instructions for %s", want)
		}
		if nativeListener(t, ctx, proc.Process.Pid) != "" {
			t.Fatal("service running behind error dialog")
		}
		if want == "WebView2" {
			lock, err := lockProfile(home)
			if err != nil {
				t.Fatal("lock held behind error dialog")
			}
			lock.Close()
		}
		user32.NewProc("PostMessageW").Call(hwnd, 0x10, 0, 0)
		if err := proc.Wait(); err == nil || proc.ProcessState.ExitCode() != 1 {
			t.Fatal("expected error exit")
		}
	}
	base = t.TempDir()
	home = filepath.Join(base, "MediaVault")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(home, "folders.json"), []byte(`{"browser":true,"folders":[]}`))
	writeFixture(t, filepath.Join(home, "WebView2"), nil)
	checkDialog("WebView2")
	checkDialog("WebView2", "desktop")
	legacy, err := lockProfile(home)
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()
	checkDialog("旧版")
	checkDialog("旧版", "desktop")
}

// Discover only this test process's listener. Production publishes no URL.
func nativeListener(t *testing.T, ctx context.Context, pid int) string {
	t.Helper()
	cmd := exec.CommandContext(ctx, "netstat.exe", "-ano", "-p", "tcp")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var addr string
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) == 5 && f[4] == strconv.Itoa(pid) && f[2] == "0.0.0.0:0" {
			if addr != "" || !strings.HasPrefix(f[1], "127.0.0.1:") {
				t.Fatal("unexpected listener")
			}
			addr = f[1]
		}
	}
	return addr
}

func dialogMessage(hwnd uintptr) string {
	var msg strings.Builder
	read := syscall.NewCallback(func(h, _ uintptr) uintptr {
		var text [2048]uint16
		user32.NewProc("SendMessageW").Call(h, 0x0D, uintptr(len(text)), uintptr(unsafe.Pointer(&text[0])))
		msg.WriteString(windows.UTF16ToString(text[:]))
		return 1
	})
	user32.NewProc("EnumChildWindows").Call(hwnd, read, 0)
	return msg.String()
}

// Invoke accessibility patterns on the test HWND only. No debug port,
// synthetic API credentials or system-wide mouse/keyboard input.
func nativeUI(t *testing.T, ctx context.Context, base string, hwnd uintptr, actions, file string) string {
	t.Helper()
	script := fmt.Sprintf(`
$ErrorActionPreference='Stop'
Add-Type -AssemblyName UIAutomationClient
Add-Type -AssemblyName UIAutomationTypes
$root=[Windows.Automation.AutomationElement]::FromHandle([IntPtr]%d)
$script:step = 0
function Find-Control($property,$value) {
  $script:step++
  $field=if ($property -eq 'Name') { [Windows.Automation.AutomationElement]::NameProperty } else { [Windows.Automation.AutomationElement]::AutomationIdProperty }
  $match=[Windows.Automation.PropertyCondition]::new($field,$value)
  $tile = $property -eq 'Name' -and $value -eq ('查看 ' + $env:VAULT_TEST_ASSET)
  if ($tile) {
    $match=[Windows.Automation.PropertyCondition]::new([Windows.Automation.AutomationElement]::ControlTypeProperty,[Windows.Automation.ControlType]::Button)
  }
  $end=[DateTime]::UtcNow.AddSeconds(10)
  do {
    if ($tile) {
      $el=$root.FindAll([Windows.Automation.TreeScope]::Descendants,$match) | Where-Object { $_.Current.Name.StartsWith($value + ' · ') } | Select-Object -First 1
    } else { $el=$root.FindFirst([Windows.Automation.TreeScope]::Descendants,$match) }
    if ($el) { return $el }
    Start-Sleep -Milliseconds 100
  } while ([DateTime]::UtcNow -lt $end)
  $all = $root.FindAll([Windows.Automation.TreeScope]::Descendants,[Windows.Automation.Condition]::TrueCondition)
  $found = @($all | ForEach-Object { $_.Current.AutomationId } | Where-Object { $_ -match '^[A-Za-z]{2,20}$' })
  throw "Missing control $property at step $script:step, visible IDs $($found -join ',')"
}
function Invoke-Control($id) {
  $control=Find-Control 'Id' $id
  $control.GetCurrentPattern([Windows.Automation.InvokePattern]::Pattern).Invoke()
}
`, hwnd) + actions
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = append(os.Environ(), "LOCALAPPDATA="+base, "VAULT_TEST_ASSET="+filepath.Base(file))
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("UI Automation: %v %s", err, out)
	}
	return string(out)
}
