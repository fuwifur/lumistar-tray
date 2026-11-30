package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
	"unsafe"
)

// Diagnostics. Every notable event goes to events.log and to a short in-memory history. A crash writes the
// history to crash.log, and each start rewrites diagnostics.txt. Nothing is sent anywhere.

const (
	eventsMaxBytes = 1 << 20 // events.log moves to events.log.old past 1 MB
	recentMax      = 80      // events kept in memory for crash.log
)

var (
	diagMu         sync.Mutex
	recent         []string
	lastKey        string
	lastWrite      time.Time
	lastAt         time.Time
	repeats        int
	pGetLastError  = sysDLL("kernel32.dll").NewProc("GetLastError")
	pRtlGetVersion = sysDLL("ntdll.dll").NewProc("RtlGetVersion")
)

// diagLog records one event. level is INFO, WARN or ERROR; area names the part of the program.
// The same message is written to events.log at most once a minute, with a count of the repeats.
// The in-memory history used by crash.log keeps every event.
func diagLog(level, area, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	now := time.Now()
	diagMu.Lock()
	defer diagMu.Unlock()
	line := fmt.Sprintf("%s %-5s %-8s %s", now.Format("2006-01-02 15:04:05.000"), level, area, msg)
	recent = append(recent, line)
	if len(recent) > recentMax {
		recent = recent[len(recent)-recentMax:]
	}
	key := level + " " + area + " " + msg
	if key == lastKey && now.Sub(lastWrite) < time.Minute {
		repeats++
		return
	}
	dir := dataDir()
	os.MkdirAll(dir, 0o755)
	p := filepath.Join(dir, "events.log")
	if fi, err := os.Stat(p); err == nil && fi.Size() > eventsMaxBytes {
		os.Rename(p, p+".old")
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	if repeats > 0 {
		fmt.Fprintf(f, "%s  (previous message repeated %d times)\n", lastAt.Format("2006-01-02 15:04:05.000"), repeats)
	}
	fmt.Fprintln(f, line)
	lastKey, lastWrite, lastAt, repeats = key, now, now, 0
}

// recentEvents returns a copy of the in-memory history.
func recentEvents() []string {
	diagMu.Lock()
	defer diagMu.Unlock()
	return append([]string(nil), recent...)
}

// hrText formats a COM or Win32 result code, for example 0x80070005.
func hrText(hr uintptr) string { return fmt.Sprintf("0x%08X", uint32(hr)) }

// lastErr returns the Win32 error code of the last failed call on this thread.
func lastErr() uint32 { return uint32(call(pGetLastError)) }

type osVersionInfo struct {
	size, major, minor, build, platform uint32
	csd                                 [128]uint16
}

// windowsVersion returns the real Windows version, not the one a compatibility manifest reports.
func windowsVersion() string {
	var v osVersionInfo
	v.size = uint32(unsafe.Sizeof(v))
	if int32(call(pRtlGetVersion, uintptr(unsafe.Pointer(&v)))) != 0 {
		return "unknown"
	}
	return fmt.Sprintf("%d.%d build %d", v.major, v.minor, v.build)
}

// startupDiagnostics rewrites diagnostics.txt and logs the start.
func startupDiagnostics() {
	text := "Lumistar " + releaseText + "\r\n" +
		"Windows " + windowsVersion() + "\r\n" +
		"Go " + runtime.Version() + " " + runtime.GOOS + "/" + runtime.GOARCH + "\r\n" +
		"Data folder " + dataDir() + "\r\n"
	writeDataFile("diagnostics.txt", text)
	diagLog("INFO", "start", "Lumistar %s on Windows %s", releaseText, windowsVersion())
}
