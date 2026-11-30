package main

import (
	"strings"
	"time"
)

// Microphone privacy lock.
//
// The microphone button mutes the microphone and sets its level to 0 in one step. While Lumistar runs, the
// guard checks the microphone every second and mutes it again, and lowers it to 0 again, if anything else
// changed it. Pressing the button again unmutes it and sets its level to 100. The lock is saved in
// settings.txt and applied again after a restart. Only integer COM calls are used (mute flag and volume
// steps), so the level is set exactly.

var micLocked bool // true while Lumistar holds the microphone muted at 0

// stepInfo returns the current volume step and the number of steps of an endpoint.
func stepInfo(ep uintptr) (cur, count int, ok bool) {
	var s, c uint32
	hr := vcall(ep, 16, ptr(&s), ptr(&c)) // IAudioEndpointVolume::GetVolumeStepInfo
	if int32(hr) < 0 || c == 0 {
		diagLog("WARN", "audio", "volume steps not available: %s", hrText(hr))
		return 0, 0, false
	}
	return int(s), int(c), true
}

// setMuteOn sets the mute flag of an endpoint and reports whether the call succeeded.
func setMuteOn(ep uintptr, on bool) bool {
	b := uintptr(0)
	if on {
		b = 1
	}
	if hr := vcall(ep, 14, b, 0); int32(hr) < 0 { // IAudioEndpointVolume::SetMute
		diagLog("ERROR", "audio", "SetMute(%v) failed: %s", on, hrText(hr))
		return false
	}
	return true
}

// stepTo moves the volume one step at a time to step 0, or to the last step when last is true.
func stepTo(ep uintptr, last bool) {
	cur, count, ok := stepInfo(ep)
	if !ok {
		return
	}
	target := 0
	if last {
		target = count - 1
	}
	for i := 0; i < count && cur != target; i++ {
		if cur < target {
			vcall(ep, 17, 0) // VolumeStepUp
		} else {
			vcall(ep, 18, 0) // VolumeStepDown
		}
		cur, _, _ = stepInfo(ep)
	}
}

// toggleMic is the microphone button: it locks the microphone when it is open and unlocks it when it is muted.
func toggleMic() {
	mu.Lock()
	cur := micMuted
	mu.Unlock()
	if cur {
		unlockMic()
	} else {
		lockMic()
	}
}

func lockMic() {
	go func() {
		defer guard()
		locked := false
		audioDoFlow(1, func(ep uintptr) {
			if !setMuteOn(ep, true) {
				return
			}
			stepTo(ep, false)
			mu.Lock()
			micLocked, micMuted = true, true
			mu.Unlock()
			locked = true
		})
		if !locked {
			diagLog("ERROR", "lock", "microphone could not be muted; the lock was not set")
			return
		}
		diagLog("INFO", "lock", "microphone muted and set to 0")
		saveTheme(false)
	}()
}

func unlockMic() {
	mu.Lock()
	micLocked, micMuted = false, false
	mu.Unlock()
	go func() {
		defer guard()
		audioDoFlow(1, func(ep uintptr) {
			setMuteOn(ep, false)
			stepTo(ep, true)
		})
		diagLog("INFO", "lock", "microphone unmuted and set to 100")
		saveTheme(false)
	}()
}

// muteGuard keeps the locked microphone muted at 0 while Lumistar runs.
func muteGuard() {
	for {
		time.Sleep(time.Second)
		mu.Lock()
		on := micLocked
		mu.Unlock()
		if !on {
			continue
		}
		audioDoFlow(1, func(ep uintptr) {
			mu.Lock()
			still := micLocked
			mu.Unlock()
			if !still {
				return
			}
			var m int32
			vcall(ep, 15, ptr(&m)) // IAudioEndpointVolume::GetMute
			if m == 0 {
				diagLog("WARN", "guard", "microphone was unmuted by someone else; muting it again")
				setMuteOn(ep, true)
			}
			if cur, _, ok := stepInfo(ep); ok && cur != 0 {
				diagLog("WARN", "guard", "microphone level was raised to step %d; lowering it to 0", cur)
				stepTo(ep, false)
			}
		})
	}
}

// muteLockLines returns the lock line for settings.txt.
func muteLockLines() string {
	mu.Lock()
	defer mu.Unlock()
	if micLocked {
		return "miclock=1\r\n"
	}
	return ""
}

// loadMuteLocks reads the lock line of settings.txt. muteGuard applies it after the start.
func loadMuteLocks(text string) {
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "miclock=1" {
			mu.Lock()
			micLocked = true
			mu.Unlock()
			diagLog("INFO", "settings", "microphone lock restored from settings")
		}
	}
}
