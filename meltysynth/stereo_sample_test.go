package meltysynth

import (
	"bytes"
	"math"
	"testing"
)

const (
	testSampleRate int32 = 44100
	testFrames     int32 = 4096
)

// stereoPairSpecs builds two equal-length linked samples: a non-zero left
// channel and a silent right channel, both marked as a looping continuous
// pair so loop synchronization is exercised as well.
func stereoPairSpecs(leftData, rightData []int16) []sf2SampleSpec {
	return []sf2SampleSpec{
		{
			name:       "PianoL",
			data:       leftData,
			startLoop:  100,
			endLoop:    testFrames - 100,
			sampleRate: testSampleRate,
			rootKey:    60,
			link:       1,
			sampleType: sampleType_Left,
		},
		{
			name:       "PianoR",
			data:       rightData,
			startLoop:  100,
			endLoop:    testFrames - 100,
			sampleRate: testSampleRate,
			rootKey:    60,
			link:       0,
			sampleType: sampleType_Right,
		},
	}
}

func TestStereoPair_LeftOnlyEnergy(t *testing.T) {
	leftData := makeSineFrames(testFrames, testSampleRate, 440, 12000)
	rightData := make([]int16, testFrames) // entirely silent

	samples := stereoPairSpecs(leftData, rightData)
	data := buildStereoTestSF2(t, samples, []sf2RegionSpec{
		{sampleIndex: 0},
	})
	sf := sf2MustParse(t, data)

	// The pairing must have been resolved on both headers.
	left := sf.SampleHeaders[0]
	right := sf.SampleHeaders[1]
	if left.linkPartner != right || right.linkPartner != left {
		t.Fatal("the reciprocal stereo link was not resolved")
	}
	if !left.isLeftChannel() {
		t.Fatal("the left sample was not recognized as a left channel")
	}

	leftOut, rightOut := renderStereoNote(t, sf, 60)

	leftEnergy := rmsEnergy(leftOut)
	rightEnergy := rmsEnergy(rightOut)
	if leftEnergy <= 0 {
		t.Fatalf("the left channel is silent, rms=%v", leftEnergy)
	}
	// All energy must stay on the left: the right channel must be exactly
	// zero, not merely quieter (the right sample contains only zeros).
	if rightEnergy != 0 {
		t.Fatalf("energy leaked into the right channel, left rms=%v right rms=%v", leftEnergy, rightEnergy)
	}

	// A non-zero right sample must likewise appear only on the right.
	samples = stereoPairSpecs(make([]int16, testFrames), makeSineFrames(testFrames, testSampleRate, 440, 12000))
	data = buildStereoTestSF2(t, samples, []sf2RegionSpec{{sampleIndex: 0}})
	sf = sf2MustParse(t, data)
	leftOut, rightOut = renderStereoNote(t, sf, 60)
	if rmsEnergy(leftOut) != 0 {
		t.Fatalf("energy leaked into the left channel, rms=%v", rmsEnergy(leftOut))
	}
	if rmsEnergy(rightOut) <= 0 {
		t.Fatalf("the right channel is silent, rms=%v", rmsEnergy(rightOut))
	}
}

func TestStereoPair_LeftOnlyEnergyWithEffectsEnabled(t *testing.T) {
	// Same isolation guarantee through the full effects-enabled render
	// path: with reverb (CC91) and chorus (CC93) sends at zero there is no
	// wet signal, so the dry left-only placement must survive unchanged.
	leftData := makeSineFrames(testFrames, testSampleRate, 440, 12000)
	rightData := make([]int16, testFrames)
	data := buildStereoTestSF2(t, stereoPairSpecs(leftData, rightData), []sf2RegionSpec{{sampleIndex: 0}})
	sf := sf2MustParse(t, data)

	settings := NewSynthesizerSettings(44100) // effects enabled by default
	s, err := NewSynthesizer(sf, settings)
	if err != nil {
		t.Fatal(err)
	}
	s.ProcessMidiMessage(0, 0xB0, 0x5B, 0) // reverb send off
	s.ProcessMidiMessage(0, 0xB0, 0x5D, 0) // chorus send off
	s.NoteOn(0, 60, 100)

	const n = 22050
	leftOut := make([]float32, n)
	rightOut := make([]float32, n)
	s.Render(leftOut, rightOut)
	if rmsEnergy(leftOut) <= 0 {
		t.Fatalf("the left channel is silent, rms=%v", rmsEnergy(leftOut))
	}
	if rmsEnergy(rightOut) != 0 {
		t.Fatalf("energy leaked into the right channel with zero effect sends, rms=%v", rmsEnergy(rightOut))
	}
}

func TestStereoPair_BothChannelsRendered(t *testing.T) {
	leftData := makeSineFrames(testFrames, testSampleRate, 440, 12000)
	rightData := makeSineFrames(testFrames, testSampleRate, 660, 9000)

	samples := stereoPairSpecs(leftData, rightData)
	data := buildStereoTestSF2(t, samples, []sf2RegionSpec{{sampleIndex: 0}})
	sf := sf2MustParse(t, data)

	leftOut, rightOut := renderStereoNote(t, sf, 60)
	if rmsEnergy(leftOut) <= 0 || rmsEnergy(rightOut) <= 0 {
		t.Fatalf("one stereo channel is silent, left rms=%v right rms=%v",
			rmsEnergy(leftOut), rmsEnergy(rightOut))
	}

	// The rendered channels must differ: they come from different wave data.
	var maxDiff float64
	for i := range leftOut {
		if d := math.Abs(float64(leftOut[i] - rightOut[i])); d > maxDiff {
			maxDiff = d
		}
	}
	if maxDiff == 0 {
		t.Fatal("the two rendered channels are identical")
	}

	// Exactly one stereo voice should be active for the note.
	settings := NewSynthesizerSettings(44100)
	settings.EnableReverbAndChorus = false
	s, err := NewSynthesizer(sf, settings)
	if err != nil {
		t.Fatal(err)
	}
	s.NoteOn(0, 60, 100)
	if s.voices.activeVoiceCount != 1 {
		t.Fatalf("expected exactly one voice for a stereo pair, got %d", s.voices.activeVoiceCount)
	}
	if !s.voices.voices[0].stereo {
		t.Fatal("the active voice was not marked stereo")
	}
}

func TestStereoPair_ChannelPanIgnored(t *testing.T) {
	leftData := makeSineFrames(testFrames, testSampleRate, 440, 12000)
	rightData := makeSineFrames(testFrames, testSampleRate, 660, 9000)
	data := buildStereoTestSF2(t, stereoPairSpecs(leftData, rightData), []sf2RegionSpec{{sampleIndex: 0}})
	sf := sf2MustParse(t, data)

	settings := NewSynthesizerSettings(44100)
	settings.EnableReverbAndChorus = false
	s, err := NewSynthesizer(sf, settings)
	if err != nil {
		t.Fatal(err)
	}
	// Hard pan the channel fully right (CC10 = 127). A stereo voice must
	// keep its encoded placement instead of folding to one channel.
	s.ProcessMidiMessage(0, 0xB0, 0x0A, 127)
	s.NoteOn(0, 60, 100)

	n := 22050
	leftOut := make([]float32, n)
	rightOut := make([]float32, n)
	s.Render(leftOut, rightOut)
	if rmsEnergy(leftOut) == 0 {
		t.Fatal("the stereo left channel disappeared under a hard right pan")
	}
	if rmsEnergy(rightOut) == 0 {
		t.Fatal("the stereo right channel disappeared under a hard right pan")
	}
}

func TestStereoPair_DuplicateRegionNotDoubled(t *testing.T) {
	// An instrument referencing both channels of the pair must still play
	// one stereo voice rather than two overlapping voices.
	leftData := makeSineFrames(testFrames, testSampleRate, 440, 12000)
	rightData := makeSineFrames(testFrames, testSampleRate, 660, 9000)
	data := buildStereoTestSF2(t, stereoPairSpecs(leftData, rightData), []sf2RegionSpec{
		{sampleIndex: 0},
		{sampleIndex: 1},
	})
	sf := sf2MustParse(t, data)

	settings := NewSynthesizerSettings(44100)
	settings.EnableReverbAndChorus = false
	s, err := NewSynthesizer(sf, settings)
	if err != nil {
		t.Fatal(err)
	}
	s.NoteOn(0, 60, 100)
	if s.voices.activeVoiceCount != 1 {
		t.Fatalf("expected one voice when both channels are referenced, got %d", s.voices.activeVoiceCount)
	}
	if !s.voices.voices[0].stereo {
		t.Fatal("the surviving voice should be the stereo voice")
	}
}

func TestStereoPair_SynchronizedPlayback(t *testing.T) {
	// Identical wave data on both channels must render identical samples:
	// attack, loop wrapping and release all advance with the same position.
	wave := makeSineFrames(testFrames, testSampleRate, 440, 12000)
	data := buildStereoTestSF2(t, stereoPairSpecs(wave, wave), []sf2RegionSpec{{sampleIndex: 0}})
	sf := sf2MustParse(t, data)

	leftOut, rightOut := renderStereoNote(t, sf, 60)
	for i := range leftOut {
		if leftOut[i] != rightOut[i] {
			t.Fatalf("channels diverged at sample %d: %v vs %v", i, leftOut[i], rightOut[i])
		}
	}
}

func TestMonoSample_StillMono(t *testing.T) {
	// Ordinary mono fonts must keep their previous behavior: the sample is
	// center-panned by default and appears on both output channels.
	wave := makeSineFrames(testFrames, testSampleRate, 440, 12000)
	samples := []sf2SampleSpec{
		{
			name:       "MonoPiano",
			data:       wave,
			startLoop:  100,
			endLoop:    testFrames - 100,
			sampleRate: testSampleRate,
			rootKey:    60,
			link:       0,
			sampleType: sampleType_Mono,
		},
	}
	data := buildStereoTestSF2(t, samples, []sf2RegionSpec{{sampleIndex: 0}})
	sf := sf2MustParse(t, data)

	if sf.SampleHeaders[0].linkPartner != nil {
		t.Fatal("a mono sample must not be linked")
	}

	leftOut, rightOut := renderStereoNote(t, sf, 60)
	leftEnergy := rmsEnergy(leftOut)
	rightEnergy := rmsEnergy(rightOut)
	if leftEnergy <= 0 || rightEnergy <= 0 {
		t.Fatalf("a center-panned mono note must be audible on both channels, left rms=%v right rms=%v", leftEnergy, rightEnergy)
	}
	// Equal center placement means equal gains (the independent cos/sin
	// pan computations differ only at float rounding level).
	if math.Abs(leftEnergy-rightEnergy) > 1e-3*math.Max(leftEnergy, rightEnergy) {
		t.Fatalf("mono center pan is unbalanced, left rms=%v right rms=%v", leftEnergy, rightEnergy)
	}

	settings := NewSynthesizerSettings(44100)
	settings.EnableReverbAndChorus = false
	s, err := NewSynthesizer(sf, settings)
	if err != nil {
		t.Fatal(err)
	}
	s.NoteOn(0, 60, 100)
	if s.voices.voices[0].stereo {
		t.Fatal("a mono region must not start a stereo voice")
	}
}

// brokenPairCase mutates a valid stereo pair fixture into one invalid
// SoundFont and asserts that loading fails with an explicit error instead
// of silently producing mono silence.
func TestBrokenStereoPairs_RejectedAtLoad(t *testing.T) {
	wave := makeSineFrames(testFrames, testSampleRate, 440, 12000)

	cases := []struct {
		name    string
		mutate  func(samples []sf2SampleSpec) []sf2SampleSpec
		regions []sf2RegionSpec
	}{
		{
			name: "left links to out-of-range sample",
			mutate: func(samples []sf2SampleSpec) []sf2SampleSpec {
				samples[0].link = 99
				return samples
			},
		},
		{
			name: "non-reciprocal link",
			mutate: func(samples []sf2SampleSpec) []sf2SampleSpec {
				samples[1].link = 1 // right points to itself instead of the left
				return samples
			},
		},
		{
			name: "both samples marked left",
			mutate: func(samples []sf2SampleSpec) []sf2SampleSpec {
				samples[1].sampleType = sampleType_Left
				return samples
			},
		},
		{
			name: "partner points at a mono sample",
			mutate: func(samples []sf2SampleSpec) []sf2SampleSpec {
				samples[1].sampleType = sampleType_Mono
				return samples
			},
		},
		{
			name: "conflicting sample rates",
			mutate: func(samples []sf2SampleSpec) []sf2SampleSpec {
				samples[1].sampleRate = 22050
				return samples
			},
		},
		{
			name: "conflicting loop lengths",
			mutate: func(samples []sf2SampleSpec) []sf2SampleSpec {
				samples[1].endLoop = testFrames - 200
				return samples
			},
		},
		{
			name: "conflicting root keys",
			mutate: func(samples []sf2SampleSpec) []sf2SampleSpec {
				samples[1].rootKey = 48
				return samples
			},
		},
		{
			name: "rom flag on the left sample",
			mutate: func(samples []sf2SampleSpec) []sf2SampleSpec {
				samples[0].sampleType |= sampleType_RomFlag
				return samples
			},
		},
		{
			name: "out-of-range sample end",
			mutate: func(samples []sf2SampleSpec) []sf2SampleSpec {
				samples[0].endOverride = 1_000_000
				return samples
			},
		},
		{
			name: "out-of-range loop points",
			mutate: func(samples []sf2SampleSpec) []sf2SampleSpec {
				samples[0].startLoop = testFrames - 50
				samples[0].endLoop = testFrames + 50
				return samples
			},
		},
		{
			name: "mono sample carrying a link",
			mutate: func(samples []sf2SampleSpec) []sf2SampleSpec {
				samples[0].sampleType = sampleType_Mono
				samples[1].sampleType = sampleType_Mono
				samples[0].link = 1
				samples[1].link = 0
				return samples
			},
			regions: []sf2RegionSpec{{sampleIndex: 0}},
		},
		{
			name: "unknown sample type",
			mutate: func(samples []sf2SampleSpec) []sf2SampleSpec {
				samples[0].sampleType = 7
				return samples
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			samples := stereoPairSpecs(wave, wave)
			samples = tc.mutate(samples)
			regions := tc.regions
			if regions == nil {
				regions = []sf2RegionSpec{{sampleIndex: 0}}
			}
			data := buildStereoTestSF2(t, samples, regions)
			if _, err := NewSoundFont(bytes.NewReader(data)); err == nil {
				t.Fatalf("expected the broken pair %q to be rejected", tc.name)
			}
		})
	}
}

func TestStereoPair_ReleaseStopsBothChannels(t *testing.T) {
	wave := makeSineFrames(testFrames, testSampleRate, 440, 12000)
	// Loop continuously so the voice is still alive when the note is released.
	regions := []sf2RegionSpec{{
		sampleIndex: 0,
		gens:        []generator{{generatorType: gen_SampleModes, value: uint16(loop_Continuous)}},
	}}
	data := buildStereoTestSF2(t, stereoPairSpecs(wave, wave), regions)
	sf := sf2MustParse(t, data)

	settings := NewSynthesizerSettings(44100)
	settings.EnableReverbAndChorus = false
	s, err := NewSynthesizer(sf, settings)
	if err != nil {
		t.Fatal(err)
	}
	s.NoteOn(0, 60, 100)

	bufL := make([]float32, 4410)
	bufR := make([]float32, 4410)
	s.Render(bufL, bufR)
	if s.voices.activeVoiceCount != 1 {
		t.Fatalf("expected one active voice, got %d", s.voices.activeVoiceCount)
	}

	s.NoteOff(0, 60)
	// Render well past the longest possible release; both oscillators and
	// the single shared envelope must terminate together.
	for i := 0; i < 20; i++ {
		s.Render(bufL, bufR)
	}
	if s.voices.activeVoiceCount != 0 {
		t.Fatalf("the stereo voice did not terminate, active voices=%d", s.voices.activeVoiceCount)
	}
}
