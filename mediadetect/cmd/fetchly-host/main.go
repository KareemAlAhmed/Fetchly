//go:build windows

// fetchly-host is the browser extension's native messaging host: the one thing a browser
// extension cannot do itself is start a program, and the extension needs Fetchly running
// to hand it the browser's downloads. The browser starts this host (it is registered under
// the browsers' NativeMessagingHosts keys by the installer, for Fetchly's extension only),
// sends it one message, reads the answer, and the host exits.
//
// Messages (the browser's framing: a 32-bit length in native byte order, then JSON):
//
//	{"op":"start"}  -> {"ok":true,"started":true}   Fetchly was started
//	                -> {"ok":true,"running":true}   it was running already
//	                -> {"ok":false,"error":"..."}
//
// It does nothing else: no files, no network. Fetchly is started with --background: its main
// window stays hidden (the tray icon opens it) and only the download dialog shows.
package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

const appExe = "Fetchly.exe"

func main() {
	var req struct {
		Op string `json:"op"`
	}
	if err := read(os.Stdin, &req); err != nil {
		os.Exit(1)
	}
	switch req.Op {
	case "start":
		write(os.Stdout, start())
	default:
		write(os.Stdout, map[string]any{"ok": false, "error": "unknown op"})
	}
}

func start() map[string]any {
	if running() {
		return map[string]any{"ok": true, "running": true}
	}
	self, err := os.Executable()
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	// The host lives in Fetchly's core folder, next to the engine.
	exe := filepath.Join(filepath.Dir(filepath.Dir(self)), appExe)
	if _, err := os.Stat(exe); err != nil {
		return map[string]any{"ok": false, "error": "Fetchly.exe was not found next to the host"}
	}
	if err := launch(exe); err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	return map[string]any{"ok": true, "started": true}
}

// launch starts Fetchly on its own: out of the browser's job (the browser may close the
// host's job, and everything in it, when the message is answered) when the job allows it.
func launch(exe string) error {
	const createBreakawayFromJob = 0x01000000
	const createNewProcessGroup = 0x00000200
	try := func(flags uint32) error {
		c := exec.Command(exe, "--background")
		c.Dir = filepath.Dir(exe)
		c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: flags}
		if err := c.Start(); err != nil {
			return err
		}
		return c.Process.Release()
	}
	err := try(createBreakawayFromJob | createNewProcessGroup)
	if errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
		err = try(createNewProcessGroup) // the job does not allow breaking away
	}
	return err
}

// running: a Fetchly.exe is running for this user already (two would fight over the engine's port).
func running() bool {
	snap, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(snap)
	var pe syscall.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	for err = syscall.Process32First(snap, &pe); err == nil; err = syscall.Process32Next(snap, &pe) {
		if strings.EqualFold(syscall.UTF16ToString(pe.ExeFile[:]), appExe) {
			return true
		}
	}
	return false
}

func read(r io.Reader, v any) error {
	var n uint32
	if err := binary.Read(r, binary.LittleEndian, &n); err != nil {
		return err
	}
	if n == 0 || n > 64*1024 {
		return errors.New("bad message length")
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func write(w io.Writer, v any) {
	b, _ := json.Marshal(v)
	binary.Write(w, binary.LittleEndian, uint32(len(b)))
	w.Write(b)
}
