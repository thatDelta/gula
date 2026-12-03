package main

import (
	"encoding/binary"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
)

const sampleRate = 22050

// --- tiny synth: no audio assets needed ---

func mix(dst []float64, at int, src []float64, gain float64) []float64 {
	if need := at + len(src); need > len(dst) {
		dst = append(dst, make([]float64, need-len(dst))...)
	}
	for i, v := range src {
		dst[at+i] += v * gain
	}
	return dst
}

func sec(s float64) int { return int(s * sampleRate) }

// sniper "thwack": noise crack + low thump + slap-back echo.
func shotSamples() []float64 {
	n := sec(0.5)
	s := make([]float64, n)
	r := rand.New(rand.NewSource(7))
	for i := range s {
		t := float64(i) / sampleRate
		crack := (r.Float64()*2 - 1) * math.Exp(-t*38)
		thump := math.Sin(2*math.Pi*(70-40*t)*t) * math.Exp(-t*14)
		s[i] = crack*0.9 + thump*0.9
	}
	out := mix(nil, 0, s, 1)
	out = mix(out, sec(0.22), s, 0.3) // echo
	return out
}

func hitmarker() []float64 {
	n := sec(0.09)
	s := make([]float64, n)
	for i := range s {
		t := float64(i) / sampleRate
		s[i] = (math.Sin(2*math.Pi*1900*t) + 0.5*math.Sin(2*math.Pi*3100*t)) * math.Exp(-t*55)
	}
	return s
}

// MLG airhorn-ish: detuned saw stack with a pitch dip + vibrato.
func airhorn(dur float64) []float64 {
	n := sec(dur)
	s := make([]float64, n)
	freqs := []float64{466, 587, 698}
	for i := range s {
		t := float64(i) / sampleRate
		env := math.Min(1, t*60) * math.Min(1, (dur-t)*14)
		var v float64
		for _, f := range freqs {
			ph := f * (1 + 0.012*math.Sin(2*math.Pi*6*t)) * t
			for h := 1.0; h <= 6; h++ {
				v += math.Sin(2*math.Pi*ph*h) / h
			}
		}
		s[i] = v / float64(len(freqs)) * env * 0.45
	}
	return s
}

func writeWAV(path string, samples []float64) error {
	peak := 0.0
	for _, v := range samples {
		peak = math.Max(peak, math.Abs(v))
	}
	if peak < 1e-9 {
		peak = 1
	}
	data := make([]byte, 0, len(samples)*2)
	for _, v := range samples {
		x := int16(v / peak * 0.9 * 32767)
		data = binary.LittleEndian.AppendUint16(data, uint16(x))
	}
	h := make([]byte, 0, 44)
	h = append(h, "RIFF"...)
	h = binary.LittleEndian.AppendUint32(h, uint32(36+len(data)))
	h = append(h, "WAVEfmt "...)
	h = binary.LittleEndian.AppendUint32(h, 16)
	h = binary.LittleEndian.AppendUint16(h, 1)
	h = binary.LittleEndian.AppendUint16(h, 1)
	h = binary.LittleEndian.AppendUint32(h, sampleRate)
	h = binary.LittleEndian.AppendUint32(h, sampleRate*2)
	h = binary.LittleEndian.AppendUint16(h, 2)
	h = binary.LittleEndian.AppendUint16(h, 16)
	h = append(h, "data"...)
	h = binary.LittleEndian.AppendUint32(h, uint32(len(data)))
	return os.WriteFile(path, append(h, data...), 0o600)
}

var (
	soundOnce sync.Once
	soundDir  string
)

func soundFile(name string, gen func() []float64) string {
	soundOnce.Do(func() { soundDir, _ = os.MkdirTemp("", "gula-sfx-") })
	if soundDir == "" {
		return ""
	}
	p := filepath.Join(soundDir, name+".wav")
	if _, err := os.Stat(p); err != nil {
		if writeWAV(p, gen()) != nil {
			return ""
		}
	}
	return p
}

func cleanupSounds() {
	if soundDir != "" {
		os.RemoveAll(soundDir)
	}
}

func isTermux() bool { return runtime.GOOS == "android" || os.Getenv("TERMUX_VERSION") != "" }

// bell rings the terminal bell: the universal fallback (works over SSH and in Termux).
func bell() { _, _ = os.Stderr.WriteString("\a") }

func start(name string, env []string, args ...string) bool {
	bin, err := exec.LookPath(name)
	if err != nil {
		return false
	}
	cmd := exec.Command(bin, args...)
	cmd.Env = append(os.Environ(), env...)
	return cmd.Start() == nil
}

func playFile(p string) {
	if p == "" || os.Getenv("GULA_MUTE") != "" {
		return
	}
	bell()
	switch {
	case runtime.GOOS == "windows":
		start("powershell", []string{"GULA_WAV=" + p}, "-NoProfile", "-WindowStyle", "Hidden", "-Command",
			"(New-Object Media.SoundPlayer $env:GULA_WAV).PlaySync()")
	case isTermux():
		// needs the Termux:API app + `pkg install termux-api`; the bell above is the fallback
		start("termux-media-player", nil, "play", p)
		start("termux-vibrate", nil, "-d", "400")
	case runtime.GOOS == "darwin":
		start("afplay", nil, p)
	default:
		for _, cmd := range [][]string{{"pw-play"}, {"paplay"}, {"aplay", "-q"}, {"ffplay", "-nodisp", "-autoexit", "-loglevel", "quiet"}} {
			if start(cmd[0], nil, append(cmd[1:], p)...) {
				return
			}
		}
	}
}

// PlayBought: SNIPER SHOT -> HITMARKER -> AIRHORN.
func PlayBought() {
	playFile(soundFile("bought", func() []float64 {
		out := mix(nil, 0, shotSamples(), 1)
		out = mix(out, sec(0.38), hitmarker(), 0.8)
		out = mix(out, sec(0.62), airhorn(0.9), 0.8)
		return out
	}))
}

// PlayPickup: three airhorn blasts.
func PlayPickup() {
	playFile(soundFile("pickup", func() []float64 {
		var out []float64
		for i := 0; i < 3; i++ {
			out = mix(out, sec(float64(i)*0.55), airhorn(0.4), 1)
		}
		return out
	}))
}

func PlayMiss() { playFile(soundFile("hit", hitmarker)) }

const winToast = `[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] > $null
$x = [Windows.UI.Notifications.ToastNotificationManager]::GetTemplateContent(1)
$t = $x.GetElementsByTagName('text')
$t.Item(0).AppendChild($x.CreateTextNode($env:GULA_T)) > $null
$t.Item(1).AppendChild($x.CreateTextNode($env:GULA_B)) > $null
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier('Gula').Show([Windows.UI.Notifications.ToastNotification]::new($x))`

// Desktop pops a notification: notify-send (Linux), osascript (macOS), PowerShell toast (Windows),
// termux-notification (Android/Termux). Text goes through env vars / argv, never into a shell string.
func Desktop(title, body string, critical bool) {
	if os.Getenv("GULA_MUTE") != "" {
		return
	}
	bell()
	switch {
	case runtime.GOOS == "windows":
		start("powershell", []string{"GULA_T=" + title, "GULA_B=" + body}, "-NoProfile", "-WindowStyle", "Hidden", "-Command", winToast)
	case isTermux():
		start("termux-notification", nil, "--title", title, "--content", body, "--priority", "max")
	case runtime.GOOS == "darwin":
		start("osascript", []string{"GULA_T=" + title, "GULA_B=" + body}, "-e",
			`display notification (system attribute "GULA_B") with title (system attribute "GULA_T")`)
	default:
		urg := "normal"
		if critical {
			urg = "critical"
		}
		start("notify-send", nil, "-a", "Gula", "-u", urg, title, body)
	}
}
