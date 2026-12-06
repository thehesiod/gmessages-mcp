// Package audio measures whether a G.711 mu-law voicemail recording contains any sound.
package audio

import (
	"encoding/binary"
	"math"
)

const (
	sampleRate = 8000
	frameLen   = sampleRate / 50 // 20 ms
	// A 20 ms frame counts as sound when its RMS is above this level. Line noise / comfort
	// noise on an empty voicemail sits well below -50 dBFS; quiet speech is around -35 dBFS.
	soundThresholdDBFS = -45.0
)

type Stats struct {
	DurationSec float64 `json:"duration_sec"`
	SoundSec    float64 `json:"sound_sec"`    // total length of 20 ms frames above the threshold
	PeakDBFS    float64 `json:"peak_dbfs"`    // loudest sample
	RMSDBFS     float64 `json:"rms_dbfs"`     // whole-recording RMS
	LoudestDBFS float64 `json:"loudest_dbfs"` // loudest 20 ms frame
}

// decode is the standard G.711 mu-law expansion to 16-bit linear PCM.
func decode(b byte) int16 {
	u := ^b
	t := (int16(u&0x0f)<<3 + 0x84) << (u & 0x70 >> 4)
	if u&0x80 != 0 {
		return 0x84 - t
	}

	return t - 0x84
}

func dbfs(rms float64) float64 {
	if rms <= 0 {
		return -120
	}

	return math.Round(20*math.Log10(rms/32768)*10) / 10
}

// Analyze measures a raw 8 kHz mu-law recording.
func Analyze(data []byte) Stats {
	st := Stats{DurationSec: float64(len(data)) / sampleRate, LoudestDBFS: -120}
	var total float64
	var peak int
	for start := 0; start < len(data); start += frameLen {
		end := min(start+frameLen, len(data))
		var sum float64
		for _, b := range data[start:end] {
			s := int(decode(b))
			sum += float64(s * s)
			peak = max(peak, abs(s))
		}
		total += sum
		frame := dbfs(math.Sqrt(sum / float64(end-start)))
		st.LoudestDBFS = max(st.LoudestDBFS, frame)
		if frame > soundThresholdDBFS {
			st.SoundSec += float64(end-start) / sampleRate
		}
	}
	st.PeakDBFS = dbfs(float64(peak))
	if len(data) > 0 {
		st.RMSDBFS = dbfs(math.Sqrt(total / float64(len(data))))
	}
	st.SoundSec = math.Round(st.SoundSec*100) / 100

	return st
}

func abs(x int) int {
	if x < 0 {
		return -x
	}

	return x
}

// WAV decodes a raw 8 kHz mu-law recording into a 16-bit PCM mono WAV file (plays in any player,
// unlike Google's 8 kHz MPEG-2.5 mp3).
func WAV(data []byte) []byte {
	pcmLen := len(data) * 2
	out := make([]byte, 44, 44+pcmLen)
	copy(out[0:], "RIFF")
	binary.LittleEndian.PutUint32(out[4:], uint32(36+pcmLen))
	copy(out[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(out[16:], 16)           // fmt chunk size
	binary.LittleEndian.PutUint16(out[20:], 1)            // PCM
	binary.LittleEndian.PutUint16(out[22:], 1)            // mono
	binary.LittleEndian.PutUint32(out[24:], sampleRate)   // sample rate
	binary.LittleEndian.PutUint32(out[28:], sampleRate*2) // byte rate
	binary.LittleEndian.PutUint16(out[32:], 2)            // block align
	binary.LittleEndian.PutUint16(out[34:], 16)           // bits per sample
	copy(out[36:], "data")
	binary.LittleEndian.PutUint32(out[40:], uint32(pcmLen))
	for _, b := range data {
		out = binary.LittleEndian.AppendUint16(out, uint16(decode(b)))
	}

	return out
}
