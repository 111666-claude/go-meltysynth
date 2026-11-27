package meltysynth

import (
	"math"
	"testing"
)

// makeConstantSoundFont builds a synthetic SoundFont whose samples are
// constant-valued loops: the "positive" sample is always +16000 and the
// "negative" sample is always -16000. This makes voice stealing show up as
// an abrupt sign flip in the output PCM.
//
// Patch 0: positive sample.
// Patch 1: negative sample.
// Patch 2: positive sample with an exclusive class assigned.
func makeConstantSoundFont(sampleRate int32) *SoundFont {
	const sampleLength = 256

	waveData := make([]int16, 2*sampleLength+8)
	for i := 0; i < sampleLength; i++ {
		waveData[i] = 16000
		waveData[sampleLength+i] = -16000
	}

	headers := []*SampleHeader{
		{
			Name:          "positive",
			Start:         0,
			End:           sampleLength,
			StartLoop:     0,
			EndLoop:       sampleLength,
			SampleRate:    sampleRate,
			OriginalPitch: 60,
		},
		{
			Name:          "negative",
			Start:         sampleLength,
			End:           2 * sampleLength,
			StartLoop:     sampleLength,
			EndLoop:       2 * sampleLength,
			SampleRate:    sampleRate,
			OriginalPitch: 60,
		},
	}

	makeInstrument := func(name string, sampleId uint16, exclusiveClass uint16) *Instrument {
		instrument := &Instrument{Name: name}
		generators := []generator{
			{generatorType: gen_SampleModes, value: 1}, // loop continuously
			{generatorType: gen_SampleID, value: sampleId},
		}
		if exclusiveClass != 0 {
			generators = append(generators, generator{generatorType: gen_ExclusiveClass, value: exclusiveClass})
		}
		local := &zone{generators: generators}
		region, err := createInstrumentRegion(instrument, createEmptyZone(), local, headers)
		if err != nil {
			panic(err)
		}
		instrument.Regions = []*InstrumentRegion{region}
		return instrument
	}

	instruments := []*Instrument{
		makeInstrument("positive", 0, 0),
		makeInstrument("negative", 1, 0),
		makeInstrument("exclusive", 0, 1),
	}

	makePreset := func(name string, patchNumber int32, instrumentId uint16) *Preset {
		preset := &Preset{Name: name, PatchNumber: patchNumber, BankNumber: 0}
		local := &zone{generators: []generator{{generatorType: gen_Instrument, value: instrumentId}}}
		region, err := createPresetRegion(preset, createEmptyZone(), local, instruments)
		if err != nil {
			panic(err)
		}
		preset.Regions = []*PresetRegion{region}
		return preset
	}

	presets := []*Preset{
		makePreset("positive", 0, 0),
		makePreset("negative", 1, 1),
		makePreset("exclusive", 2, 2),
	}

	return &SoundFont{
		WaveData:      waveData,
		SampleHeaders: headers,
		Presets:       presets,
		Instruments:   instruments,
	}
}

func newStealingTestSynthesizer(t *testing.T, smooth bool) *Synthesizer {
	settings := NewSynthesizerSettings(44100)
	settings.MaximumPolyphony = 8
	settings.EnableSmoothVoiceStealing = smooth
	synthesizer, err := NewSynthesizer(makeConstantSoundFont(44100), settings)
	if err != nil {
		t.Fatal(err)
	}
	return synthesizer
}

func renderMono(synthesizer *Synthesizer, length int) []float32 {
	left := make([]float32, length)
	right := make([]float32, length)
	synthesizer.Render(left, right)
	return left
}

func maxAdjacentDiff(data []float32, from int) float32 {
	var result float32
	for i := from; i < len(data)-1; i++ {
		diff := float32(math.Abs(float64(data[i+1] - data[i])))
		if diff > result {
			result = diff
		}
	}
	return result
}

// Fill the polyphony with positive voices, then steal one with a negative voice.
func playStealScenario(synthesizer *Synthesizer) []float32 {
	for key := int32(60); key < 68; key++ {
		synthesizer.NoteOn(0, key, 100)
	}
	pre := renderMono(synthesizer, 2048)

	// Switch to the negative patch; the new note exceeds the polyphony and
	// forces one of the positive voices to be stolen.
	synthesizer.ProcessMidiMessage(0, 0xC0, 1, 0)
	synthesizer.NoteOn(0, 60, 100)
	post := renderMono(synthesizer, 2048)

	return append(pre, post...)
}

func TestVoiceStealing_HardStealFlipsInstantly(t *testing.T) {
	synthesizer := newStealingTestSynthesizer(t, false)
	data := playStealScenario(synthesizer)

	// The steady-state level before the steal (8 equal positive voices).
	var level float32
	for i := 1500; i < 2048; i++ {
		level = float32(math.Max(float64(level), math.Abs(float64(data[i]))))
	}
	if level < 0.1 {
		t.Fatalf("the signal is too small: %v", level)
	}

	// Without smoothing, the output jumps by two per-voice amplitudes
	// (a positive voice is removed and a negative one added) right at the
	// stealing point.
	diff := maxAdjacentDiff(data, 2000)
	if !(diff > level/8) {
		t.Fatalf("expected a full-scale flip without smoothing: level=%v diff=%v", level, diff)
	}

	// The default mode must not allocate any extra tail voices.
	if synthesizer.voices.fadeVoiceCount != 0 || len(synthesizer.voices.inactive) != 0 {
		t.Fatalf("the default mode must not keep fade-out tails")
	}
}

func TestVoiceStealing_SmoothStealDoesNotFlip(t *testing.T) {
	synthesizer := newStealingTestSynthesizer(t, true)
	data := playStealScenario(synthesizer)

	var level float32
	for i := 1500; i < 2048; i++ {
		level = float32(math.Max(float64(level), math.Abs(float64(data[i]))))
	}
	if level < 0.1 {
		t.Fatalf("the signal is too small: %v", level)
	}

	// With smoothing enabled, the stolen voice fades out and the new voice
	// fades in, so no full-scale flip may occur around the stealing point.
	diff := maxAdjacentDiff(data, 2000)
	if !(diff < level/32) {
		t.Fatalf("smooth stealing still produces a discontinuity: level=%v diff=%v", level, diff)
	}
}

func TestVoiceStealing_ChunkedRenderingMatchesOneShot(t *testing.T) {
	for _, smooth := range []bool{false, true} {
		renderWithChunkSize := func(chunk int) []float32 {
			synthesizer := newStealingTestSynthesizer(t, smooth)

			// All events are issued before rendering, so the event timing
			// does not depend on the chunk size.
			for key := int32(60); key < 68; key++ {
				synthesizer.NoteOn(0, key, 100)
			}
			synthesizer.ProcessMidiMessage(0, 0xC0, 1, 0)
			synthesizer.NoteOn(0, 60, 100)

			const total = 5000
			out := make([]float32, 0, total)
			for len(out) < total {
				n := chunk
				if total-len(out) < n {
					n = total - len(out)
				}
				left := make([]float32, n)
				right := make([]float32, n)
				synthesizer.Render(left, right)
				out = append(out, left...)
			}
			return out
		}

		reference := renderWithChunkSize(5000)
		for _, chunk := range []int{1, 7, 63, 64, 65, 333} {
			got := renderWithChunkSize(chunk)
			if len(got) != len(reference) {
				t.Fatalf("smooth=%v chunk=%d: length mismatch", smooth, chunk)
			}
			for i := range reference {
				if got[i] != reference[i] {
					t.Fatalf("smooth=%v chunk=%d: sample %d differs: %v vs %v", smooth, chunk, i, got[i], reference[i])
				}
			}
		}
	}
}

func TestVoiceStealing_TailVoicesAreBounded(t *testing.T) {
	synthesizer := newStealingTestSynthesizer(t, true)

	left := make([]float32, 16)
	right := make([]float32, 16)

	// Steal a voice on every iteration; the fades (220 samples) are much
	// longer than the interval between steals, so the fade pool would grow
	// without bound if it were not capped.
	for i := 0; i < 500; i++ {
		synthesizer.ProcessMidiMessage(0, 0xC0, int32(i%2), 0)
		synthesizer.NoteOn(0, int32(60+i%12), 100)
		synthesizer.Render(left, right)

		if synthesizer.voices.activeVoiceCount > 8 {
			t.Fatalf("too many active voices: %d", synthesizer.voices.activeVoiceCount)
		}
		if synthesizer.voices.fadeVoiceCount > 8 {
			t.Fatalf("the fade pool grew beyond its bound: %d", synthesizer.voices.fadeVoiceCount)
		}
		if got := int32(len(synthesizer.voices.inactive)) + synthesizer.voices.fadeVoiceCount; got != 8 {
			t.Fatalf("voice objects leaked: inactive+fading=%d, want 8", got)
		}
	}

	// Once the event stream stops, all tails finish and their objects are recycled.
	synthesizer.Render(make([]float32, 4096), make([]float32, 4096))
	if synthesizer.voices.fadeVoiceCount != 0 {
		t.Fatalf("fade-out tails did not finish: %d", synthesizer.voices.fadeVoiceCount)
	}
	if len(synthesizer.voices.inactive) != 8 {
		t.Fatalf("tail voice objects were not recycled: %d", len(synthesizer.voices.inactive))
	}
}

func TestVoiceStealing_ExclusiveClass(t *testing.T) {
	synthesizer := newStealingTestSynthesizer(t, true)

	// The exclusive-class patch: a new note replaces the previous one of the
	// same class even though the polyphony is not exhausted.
	synthesizer.ProcessMidiMessage(0, 0xC0, 2, 0)
	synthesizer.NoteOn(0, 60, 100)
	renderMono(synthesizer, 512)
	if synthesizer.voices.activeVoiceCount != 1 {
		t.Fatalf("unexpected active voice count: %d", synthesizer.voices.activeVoiceCount)
	}

	synthesizer.NoteOn(0, 64, 100)
	if synthesizer.voices.activeVoiceCount != 1 {
		t.Fatalf("exclusive class must keep a single active voice: %d", synthesizer.voices.activeVoiceCount)
	}
	if synthesizer.voices.fadeVoiceCount != 1 {
		t.Fatalf("the replaced exclusive voice should fade out: %d", synthesizer.voices.fadeVoiceCount)
	}

	renderMono(synthesizer, 1024)
	if synthesizer.voices.fadeVoiceCount != 0 {
		t.Fatalf("the fade-out tail did not finish: %d", synthesizer.voices.fadeVoiceCount)
	}
}

func TestVoiceStealing_ReleasePhaseAndHoldPedal(t *testing.T) {
	// A voice in its release phase is the preferred victim and fades out
	// instead of being cut off.
	synthesizer := newStealingTestSynthesizer(t, true)
	for key := int32(60); key < 68; key++ {
		synthesizer.NoteOn(0, key, 100)
	}
	renderMono(synthesizer, 1024)
	synthesizer.NoteOff(0, 60)
	renderMono(synthesizer, 128) // let the release start; the voice is still audible

	synthesizer.ProcessMidiMessage(0, 0xC0, 1, 0)
	synthesizer.NoteOn(0, 60, 100)
	if synthesizer.voices.fadeVoiceCount != 1 {
		t.Fatalf("the released voice should be stolen and fade out: %d", synthesizer.voices.fadeVoiceCount)
	}
	renderMono(synthesizer, 2048)
	if synthesizer.voices.fadeVoiceCount != 0 {
		t.Fatalf("the fade-out tail did not finish: %d", synthesizer.voices.fadeVoiceCount)
	}

	// Voices held by the sustain pedal can be stolen the same way.
	synthesizer = newStealingTestSynthesizer(t, true)
	synthesizer.ProcessMidiMessage(0, 0xB0, 0x40, 127) // hold pedal on
	for key := int32(60); key < 68; key++ {
		synthesizer.NoteOn(0, key, 100)
	}
	for key := int32(60); key < 68; key++ {
		synthesizer.NoteOff(0, key) // kept alive by the pedal
	}
	renderMono(synthesizer, 512)

	synthesizer.ProcessMidiMessage(0, 0xC0, 1, 0)
	synthesizer.NoteOn(0, 60, 100)
	if synthesizer.voices.fadeVoiceCount != 1 {
		t.Fatalf("the pedal-held voice should be stolen and fade out: %d", synthesizer.voices.fadeVoiceCount)
	}

	synthesizer.ProcessMidiMessage(0, 0xB0, 0x40, 0) // hold pedal off
	renderMono(synthesizer, 4096)
	if synthesizer.voices.fadeVoiceCount != 0 {
		t.Fatalf("the fade-out tail did not finish: %d", synthesizer.voices.fadeVoiceCount)
	}
	if synthesizer.voices.activeVoiceCount != 1 {
		t.Fatalf("only the stolen replacement should remain: %d", synthesizer.voices.activeVoiceCount)
	}
}

func TestVoiceStealing_SettingsValidation(t *testing.T) {
	settings := NewSynthesizerSettings(44100)
	settings.EnableSmoothVoiceStealing = true

	settings.VoiceStealingFadeSeconds = 0
	if err := settings.validate(); err == nil {
		t.Fatalf("a zero fade length must be rejected")
	}

	settings.VoiceStealingFadeSeconds = -1
	if err := settings.validate(); err == nil {
		t.Fatalf("a negative fade length must be rejected")
	}

	settings.VoiceStealingFadeSeconds = 2
	if err := settings.validate(); err == nil {
		t.Fatalf("a fade length above one second must be rejected")
	}

	settings.VoiceStealingFadeSeconds = 0.005
	if err := settings.validate(); err != nil {
		t.Fatalf("the default fade length must be accepted: %v", err)
	}

	// When the smooth mode is disabled, the fade length is not validated.
	settings.EnableSmoothVoiceStealing = false
	settings.VoiceStealingFadeSeconds = 0
	if err := settings.validate(); err != nil {
		t.Fatalf("the fade length must be ignored when disabled: %v", err)
	}
}
