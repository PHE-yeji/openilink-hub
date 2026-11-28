package ilink

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/youthlin/silk"
)

// TestSilkRoundTripFiles verifies real PCM/SILK/WAV files in an isolated,
// platform-native temporary directory. Every write and readback is checked.
func TestSilkRoundTripFiles(t *testing.T) {
	const sampleRate = 24000
	const durationMs = 3000 // 3 seconds
	dir := t.TempDir()
	write := func(name string, data []byte) {
		t.Helper()
		writeSilkFixture(t, filepath.Join(dir, name), data)
	}

	// Step 1: Generate a 440Hz sine wave PCM (audible tone)
	pcm := generateSineWave(440, sampleRate, durationMs)
	write("silk_test_1_original.pcm", pcm)
	t.Logf("Step 1: PCM %d bytes (24kHz 16bit mono, 3s)", len(pcm))

	// Step 2: Wrap as WAV
	wav := buildWAV(pcm, sampleRate, 1, 16)
	write("silk_test_2_original.wav", wav)
	t.Logf("Step 2: WAV %d bytes", len(wav))

	// Step 3: Encode PCM → SILK with STX (simulates what WeChat would have)
	silkData, err := silk.Encode(bytes.NewReader(pcm), silk.SampleRate(sampleRate), silk.Stx(true))
	if err != nil {
		t.Fatalf("Step 3: encode failed: %v", err)
	}
	write("silk_test_3_encoded.silk", silkData)
	t.Logf("Step 3: SILK %d bytes, header: %02x %02x %02x", len(silkData), silkData[0], silkData[1], silkData[2])

	// Step 4: Decode SILK → PCM (simulates DownloadVoice)
	decoded, err := silk.Decode(bytes.NewReader(silkData), silk.WithSampleRate(sampleRate))
	if err != nil {
		t.Fatalf("Step 4: decode failed: %v", err)
	}
	write("silk_test_4_decoded.pcm", decoded)
	t.Logf("Step 4: decoded PCM %d bytes", len(decoded))

	// Step 5: Wrap decoded PCM as WAV (this is what user downloads)
	decodedWav := buildWAV(decoded, sampleRate, 1, 16)
	write("silk_test_5_decoded.wav", decodedWav)
	t.Logf("Step 5: decoded WAV %d bytes", len(decodedWav))

	// Step 6: Re-encode (simulates sendVoice: parse WAV → extract PCM → encode SILK)
	info, err := parseWAV(decodedWav)
	if err != nil {
		t.Fatalf("Step 6a: parseWAV failed: %v", err)
	}
	t.Logf("Step 6a: parsed WAV: rate=%d ch=%d bits=%d pcm=%d",
		info.SampleRate, info.Channels, info.BitsPerSample, len(info.PCMData))

	rePCM := info.PCMData
	if info.Channels == 2 && info.BitsPerSample == 16 {
		rePCM = stereoToMono(rePCM)
		t.Logf("Step 6b: stereo→mono: %d bytes", len(rePCM))
	}

	reSilk, err := silk.Encode(bytes.NewReader(rePCM), silk.SampleRate(info.SampleRate), silk.Stx(true))
	if err != nil {
		t.Fatalf("Step 6c: re-encode failed: %v", err)
	}
	write("silk_test_6_reencoded.silk", reSilk)
	t.Logf("Step 6c: re-encoded SILK %d bytes, header: %02x %02x %02x", len(reSilk), reSilk[0], reSilk[1], reSilk[2])

	// Step 7: Decode re-encoded SILK to verify it's valid
	finalPCM, err := silk.Decode(bytes.NewReader(reSilk), silk.WithSampleRate(sampleRate))
	if err != nil {
		t.Fatalf("Step 7: decode re-encoded failed: %v", err)
	}
	finalWav := buildWAV(finalPCM, sampleRate, 1, 16)
	write("silk_test_7_final_decoded.wav", finalWav)
	t.Logf("Step 7: final WAV %d bytes", len(finalWav))

	// Summary
	t.Log("")
	t.Logf("Verified files in %s", dir)
	t.Log("")
	t.Logf("SILK sizes: original=%d, re-encoded=%d", len(silkData), len(reSilk))
	t.Logf("Byte-equal: %v", bytes.Equal(silkData, reSilk))

	// Compare SILK headers
	t.Logf("Original SILK first 20 bytes:     %x", silkData[:min(20, len(silkData))])
	t.Logf("Re-encoded SILK first 20 bytes:   %x", reSilk[:min(20, len(reSilk))])
}

func writeSilkFixture(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("read back %s: error=%v, bytes=%d; want %d", path, err, len(got), len(data))
	}
}

func generateSineWave(freqHz, sampleRate, durationMs int) []byte {
	numSamples := sampleRate * durationMs / 1000
	pcm := make([]byte, numSamples*2)
	for i := 0; i < numSamples; i++ {
		t := float64(i) / float64(sampleRate)
		val := int16(16000 * math.Sin(2*math.Pi*float64(freqHz)*t))
		binary.LittleEndian.PutUint16(pcm[i*2:], uint16(val))
	}
	return pcm
}
