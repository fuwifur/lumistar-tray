package main

import (
	"math"
	"sync/atomic"
	"time"
)

// Microphone rules. The program follows them everywhere:
//   - A muted microphone is always at level 0. It is muted at startup, when the speakers are muted,
//     and with the microphone button.
//   - Only the microphone button unmutes the microphone, and it sets the level to 100.
//   - When Lumistar closes or Windows shuts down, the microphone is left unmuted at level 0: nothing is heard,
//     and the user does not have to find the mute switch in Windows. A microphone that something else muted
//     stays muted.
//   - While Lumistar runs, a muted microphone that another program unmutes or turns up is muted again
//     within one second.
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

// micDo runs f on the default microphone and on the default communications microphone. Windows can use two
// different devices for these roles, and calling apps often use the second one. When both are the same device,
// f runs on it twice, which changes nothing the second time. Both run in one job on the audio thread, so no
// other change can come between them.
func micDo(f func(ep uintptr)) {
	audioRun(func() {
		withEndpoint(1, 0, f) // eConsole
		withEndpoint(1, 2, f) // eCommunications
	})
}

// micLeaving is set when Lumistar starts to close. From then on nothing mutes the microphone again, not
// even a mute that was still waiting its turn.
var micLeaving atomic.Bool

// lockMicEndpoint mutes the microphone and sets its level to 0.
func lockMicEndpoint(ep uintptr) bool {
	if micLeaving.Load() || !setMuteOn(ep, true) {
		return false
	}
	// IAudioEndpointVolume::SetMasterVolumeLevelScalar. The float 0.0 has the same bits as the integer 0.
	if hr := vcall(ep, 7, 0, 0); int32(hr) < 0 {
		diagLog("ERROR", "lock", "microphone level could not be set to 0: %s", hrText(hr))
	}
	mu.Lock()
	micLocked, micMuted = true, true
	mu.Unlock()
	return true
}

// unlockMicEndpoint unmutes the microphone and sets its level to 100.
func unlockMicEndpoint(ep uintptr) {
	if micLeaving.Load() {
		return
	}
	mu.Lock()
	micLocked, micMuted = false, false
	mu.Unlock()
	setMuteOn(ep, false)
	setMicLevelMax(ep)
}

// toggleMic is the microphone button. A muted microphone is unmuted and set to 100 percent; an open one is
// muted and set to 0.
func toggleMic() {
	go func() {
		defer guard()
		decided, unlock := false, false
		micDo(func(ep uintptr) {
			if !decided {
				var m int32
				vcall(ep, 15, ptr(&m)) // IAudioEndpointVolume::GetMute
				mu.Lock()
				unlock = m != 0 || micLocked
				mu.Unlock()
				decided = true
			}
			switch {
			case unlock:
				unlockMicEndpoint(ep)
				diagLog("INFO", "lock", "microphone unmuted by the user and set to 100")
			case lockMicEndpoint(ep):
				diagLog("INFO", "lock", "microphone muted and set to 0")
			default:
				diagLog("ERROR", "lock", "microphone could not be muted")
			}
		})
		refresh(false)
	}()
}

// lockMic mutes the microphone without the button: at startup, and when the speakers are muted.
func lockMic() {
	// Record the intent first, so a microphone that is plugged in later is muted by muteGuard.
	mu.Lock()
	micLocked, micMuted = true, true
	mu.Unlock()
	go func() {
		defer guard()
		micDo(func(ep uintptr) {
			if lockMicEndpoint(ep) {
				diagLog("INFO", "lock", "microphone muted and set to 0")
			}
		})
		refresh(false)
	}()
}

// leaveMicForExit sets the microphone for the time after Lumistar closes or Windows shuts down.
// It returns only after the change is made.
func leaveMicForExit() {
	micLeaving.Store(true)
	mu.Lock()
	held := micLocked // muted by Lumistar, not by something else
	micLocked = false // stops muteGuard
	mu.Unlock()
	micDo(func(ep uintptr) { leaveMicEndpoint(ep, held) })
}

// leaveMicEndpoint sets the level to 0 and then, if Lumistar holds the mute, takes the mute off. If the level
// cannot be set, the mute stays, so the microphone is never left open and audible.
func leaveMicEndpoint(ep uintptr, held bool) {
	// IAudioEndpointVolume::SetMasterVolumeLevelScalar with 0.0, before unmuting so nothing is heard between.
	if hr := vcall(ep, 7, 0, 0); int32(hr) < 0 {
		diagLog("ERROR", "lock", "on exit, microphone level could not be set to 0: %s", hrText(hr))
		return
	}
	if held && !setMuteOn(ep, false) {
		return
	}
	diagLog("INFO", "lock", "microphone left at 0 on exit")
}

// muteGuard mutes the locked microphone again, at level 0, if another program unmutes it or turns it up.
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
		micDo(func(ep uintptr) {
			mu.Lock()
			still := micLocked
			mu.Unlock()
			if !still {
				return
			}
			var m int32
			var level float32
			vcall(ep, 15, ptr(&m))    // IAudioEndpointVolume::GetMute
			vcall(ep, 9, ptr(&level)) // IAudioEndpointVolume::GetMasterVolumeLevelScalar
			if m == 0 || level > 0.001 {
				diagLog("WARN", "guard", "microphone was changed by another program; muting it again")
				lockMicEndpoint(ep)
				changed = true
			}
		})
		if changed {
			refresh(false)
		}
	}
}
