package main

import (
	"math"
	"strings"
	"time"
)

// Microphone lock.
//
// The microphone button toggles the microphone: it mutes it and sets its level to 0 at once, or unmutes it
// and sets its level to 100. Muting the speakers also locks the microphone; unmuting the speakers does not
// unlock it. While Lumistar runs, the guard checks the locked microphone every second and mutes it and sets
// it to 0 again if anything else changed it. The lock is saved in settings.txt and applied after a restart.
// Only integer COM calls are used (mute flag and volume steps), so the level is set exactly.
//
// Every change runs on the audio thread (audioDoFlow), one call at a time, so the guard cannot interleave.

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

// stepToIndex moves the volume one step at a time to target, a step index from 0 to count-1.
func stepToIndex(ep uintptr, target int) {
	cur, count, ok := stepInfo(ep)
	if !ok {
		return
	}
	target = min(max(target, 0), count-1)
	for i := 0; i < count && cur != target; i++ {
		if cur < target {
			vcall(ep, 17, 0) // VolumeStepUp
		} else {
			vcall(ep, 18, 0) // VolumeStepDown
		}
		cur, _, _ = stepInfo(ep)
	}
}

// stepTo moves the volume to step 0, or to the last step when last is true.
func stepTo(ep uintptr, last bool) {
	_, count, ok := stepInfo(ep)
	if !ok {
		return
	}
	target := 0
	if last {
		target = count - 1
	}
	stepToIndex(ep, target)
}

// setSpeakerPercent sets a level from 0 to 100 as the nearest volume step.
func setSpeakerPercent(ep uintptr, percent int) {
	_, count, ok := stepInfo(ep)
	if !ok {
		return
	}
	percent = min(max(percent, 0), 100)
	stepToIndex(ep, int(math.Round(float64(percent)*float64(count-1)/100)))
}

// lockMicEndpoint mutes the microphone and sets its level to 0. It runs on the audio thread.
func lockMicEndpoint(ep uintptr) bool {
	if !setMuteOn(ep, true) {
		return false
	}
	stepTo(ep, false)
	mu.Lock()
	micLocked, micMuted = true, true
	mu.Unlock()
	return true
}

// unlockMicEndpoint unmutes the microphone and sets its level to 100. It runs on the audio thread.
func unlockMicEndpoint(ep uintptr) {
	mu.Lock()
	micLocked, micMuted = false, false
	mu.Unlock()
	setMuteOn(ep, false)
	stepTo(ep, true)
}

// toggleMic is the microphone button. It decides from the device's real mute state and the lock.
func toggleMic() {
	go func() {
		defer guard()
		audioDoFlow(1, func(ep uintptr) {
			var m int32
			vcall(ep, 15, ptr(&m)) // IAudioEndpointVolume::GetMute
			mu.Lock()
			locked := micLocked
			mu.Unlock()
			if m != 0 || locked {
				unlockMicEndpoint(ep)
				diagLog("INFO", "lock", "microphone unmuted and set to 100")
			} else if lockMicEndpoint(ep) {
				diagLog("INFO", "lock", "microphone muted and set to 0")
			} else {
				diagLog("ERROR", "lock", "microphone could not be muted")
			}
		})
		saveTheme()
		refresh(false)
	}()
}

// lockMic locks the microphone without the button, used when the speakers are muted.
func lockMic() {
	go func() {
		defer guard()
		audioDoFlow(1, func(ep uintptr) {
			if lockMicEndpoint(ep) {
				diagLog("INFO", "lock", "microphone locked with the speakers")
			}
		})
		saveTheme()
		refresh(false)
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
