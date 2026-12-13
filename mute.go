package main

import (
	"math"
	"time"
)

// Microphone rules. The program follows them everywhere:
//   - At startup and whenever the speakers are muted, the microphone is muted.
//   - The program never changes the microphone level, except to set it to 100 after the user unmutes it.
//   - Only the microphone button unmutes the microphone. While Lumistar runs, a microphone that another
//     program unmutes is muted again within one second.
//
// Every change runs on the audio thread (audioDoFlow), one call at a time, so the guard cannot interleave.

var micLocked bool // true while Lumistar holds the microphone muted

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

// setSpeakerPercent sets a speaker level from 0 to 100 as the nearest volume step.
func setSpeakerPercent(ep uintptr, percent int) {
	_, count, ok := stepInfo(ep)
	if !ok {
		return
	}
	percent = min(max(percent, 0), 100)
	stepToIndex(ep, int(math.Round(float64(percent)*float64(count-1)/100)))
}

// setMicLevelMax sets the microphone level to 100 percent, the last volume step.
func setMicLevelMax(ep uintptr) {
	_, count, ok := stepInfo(ep)
	if !ok {
		diagLog("ERROR", "lock", "microphone level could not be set to 100")
		return
	}
	stepToIndex(ep, count-1)
}

// startMicLock runs once at startup: the microphone is muted whatever its state was.
func startMicLock() {
	lockMic()
}

// lockMicEndpoint mutes the microphone. It does not change the level.
func lockMicEndpoint(ep uintptr) bool {
	if !setMuteOn(ep, true) {
		return false
	}
	mu.Lock()
	micLocked, micMuted = true, true
	mu.Unlock()
	return true
}

// unlockMicEndpoint unmutes the microphone and sets its level to 100.
func unlockMicEndpoint(ep uintptr) {
	mu.Lock()
	micLocked, micMuted = false, false
	mu.Unlock()
	setMuteOn(ep, false)
	setMicLevelMax(ep)
}

// toggleMic is the microphone button. A muted microphone is unmuted and set to 100 percent; an open one is muted.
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
				diagLog("INFO", "lock", "microphone unmuted by the user and set to 100")
			} else if lockMicEndpoint(ep) {
				diagLog("INFO", "lock", "microphone muted")
			} else {
				diagLog("ERROR", "lock", "microphone could not be muted")
			}
		})
		refresh(false)
	}()
}

// lockMic mutes the microphone without the button: at startup, and when the speakers are muted.
func lockMic() {
	go func() {
		defer guard()
		audioDoFlow(1, func(ep uintptr) {
			if lockMicEndpoint(ep) {
				diagLog("INFO", "lock", "microphone muted")
			}
		})
		refresh(false)
	}()
}

// muteGuard mutes the locked microphone again if another program unmutes it. It never changes the level.
func muteGuard() {
	for {
		time.Sleep(time.Second)
		mu.Lock()
		on := micLocked
		mu.Unlock()
		if !on {
			continue
		}
		changed := false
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
				diagLog("WARN", "guard", "microphone was unmuted by another program; muting it again")
				setMuteOn(ep, true)
				changed = true
			}
		})
		if changed {
			refresh(false)
		}
	}
}
