package meltysynth

import (
	"bytes"
	"math"
	"testing"
)

// Acceptance tests for the bounded SF2 modulator subset.
//
// All SoundFont binaries are synthesized in-memory by buildTestSF2 (see
// sf2_builder_test.go), so the tests are independent of external files and
// exercise exact modulator byte layouts.

const (
	// Generators shared by most tests: a moderate filter cutoff (in cents,
	// well below the sample rate so the filter actually colors the signal),
	// and the mandatory sample id.
	testCutoffCents uint16 = 7000
)

func baseGenerators() []generator {
	return []generator{
		{gen_InitialFilterCutoffFrequency, testCutoffCents},
		// Continuous looping so the note sustains for the whole render.
		{gen_SampleModes, 1},
		{gen_SampleID, 0},
	}
}

func rmsOf(buf []float32) float64 {
	var sumSq float64
	for _, v := range buf {
		sumSq += float64(v) * float64(v)
	}
	return math.Sqrt(sumSq / float64(len(buf)))
}

// render returns the left-channel RMS of a note rendered with the given
// velocity and CC1 (modulation wheel) value; cc1 < 0 leaves the controller
// at its default of zero.
func render(t *testing.T, sf *SoundFont, velocity, cc1 int32) float64 {
	t.Helper()
	settings := NewSynthesizerSettings(44100)
	s, err := NewSynthesizer(sf, settings)
	if err != nil {
		t.Fatal(err)
	}
	if cc1 >= 0 {
		s.ProcessMidiMessage(0, 0xB0, 0x01, cc1)
	}
	s.NoteOn(0, 60, velocity)

	const n = 22050
	left := make([]float32, n)
	right := make([]float32, n)
	s.Render(left, right)
	return rmsOf(left)
}

// Task 3: two fixed timbres differing only in modulator amount must produce
// distinguishable PCM under identical MIDI input, while a zero amount must
// match the output with no modulator record at all.
func TestModulator_VelocityAttenuationAmounts(t *testing.T) {
	// Note-on velocity, decreasing, linear, unipolar -> initial attenuation.
	mk := func(amount int16) []testMod {
		return []testMod{{testSrcVelocityDec, amount, gen_InitialAttenuation, 0, modTransformLinear}}
	}

	none := mustParseSF2(t, buildTestSF2(t, baseGenerators(), nil, nil))
	zero := mustParseSF2(t, buildTestSF2(t, baseGenerators(), mk(0), nil))
	small := mustParseSF2(t, buildTestSF2(t, baseGenerators(), mk(200), nil))
	large := mustParseSF2(t, buildTestSF2(t, baseGenerators(), mk(800), nil))

	rmsNone := render(t, none, 100, -1)
	rmsZero := render(t, zero, 100, -1)
	rmsSmall := render(t, small, 100, -1)
	rmsLarge := render(t, large, 100, -1)

	// Zero amount must be identical to having no modulator record.
	if rmsNone != rmsZero {
		t.Fatalf("zero-amount modulator changed output: no-mod=%v zero=%v", rmsNone, rmsZero)
	}

	// Distinct positive amounts must yield distinct, monotonically quieter
	// output (attenuation reduces gain; SF2 units are 0.1 dB).
	if !(rmsLarge < rmsSmall && rmsSmall < rmsZero) {
		t.Fatalf("attenuation amounts not distinguishable/ordered: zero=%v small=%v large=%v",
			rmsZero, rmsSmall, rmsLarge)
	}

	// Require a materially different signal, not floating-point noise.
	if rmsSmall >= 0.99*rmsZero {
		t.Fatalf("small attenuation had no audible effect: zero=%v small=%v", rmsZero, rmsSmall)
	}
}

// Velocity-sourced attenuation must scale with the actual note velocity: the
// same amount produces more attenuation at high velocity (decreasing source).
func TestModulator_VelocityScalesWithVelocity(t *testing.T) {
	mods := []testMod{{testSrcVelocityDec, 500, gen_InitialAttenuation, 0, modTransformLinear}}
	sfMod := mustParseSF2(t, buildTestSF2(t, baseGenerators(), mods, nil))
	sfPlain := mustParseSF2(t, buildTestSF2(t, baseGenerators(), nil, nil))

	// The absolute attenuation (plain minus modulated RMS) introduced by the
	// decreasing-velocity source must grow as velocity grows.
	diffSoft := render(t, sfPlain, 60, -1) - render(t, sfMod, 60, -1)
	diffLoud := render(t, sfPlain, 120, -1) - render(t, sfMod, 120, -1)
	if !(diffLoud > diffSoft && diffLoud > 0) {
		t.Fatalf("velocity scaling wrong: soft diff=%v loud diff=%v", diffSoft, diffLoud)
	}
}

// CC1 -> filter cutoff: changing the modulation wheel while a note is held
// must change the rendered spectrum. A low-pass cutoff modulator makes high
// wheel values brighter, measured here by high-frequency energy.
func TestModulator_CC1Cutoff(t *testing.T) {
	// CC1, increasing, linear, unipolar -> initial filter cutoff (cents).
	mods := []testMod{{testSrcCC1Inc, 6000, gen_InitialFilterCutoffFrequency, 0, modTransformLinear}}
	sfMod := mustParseSF2(t, buildTestSF2(t, baseGenerators(), mods, nil))
	sfPlain := mustParseSF2(t, buildTestSF2(t, baseGenerators(), nil, nil))

	// With the wheel at zero the modulator contributes nothing, so output
	// must equal the plain SoundFont exactly (default behavior unchanged).
	if got := render(t, sfMod, 100, 0); got != render(t, sfPlain, 100, 0) {
		t.Fatalf("CC1 at zero changed output: mod=%v plain=%v", got, render(t, sfPlain, 100, 0))
	}

	low := render(t, sfMod, 100, 0)
	high := render(t, sfMod, 100, 127)
	if !(high > low) {
		t.Fatalf("raising CC1 did not brighten the signal: low=%v high=%v", low, high)
	}
	if high <= low*1.05 {
		t.Fatalf("CC1 cutoff effect too small: low=%v high=%v", low, high)
	}
}

// Mid-note controller changes must reach already-sounding voices: render a
// held note, move CC1 halfway through, and confirm the second half differs
// from a render where CC1 stays at zero.
func TestModulator_CC1ChangesMidNote(t *testing.T) {
	mods := []testMod{{testSrcCC1Inc, 6000, gen_InitialFilterCutoffFrequency, 0, modTransformLinear}}
	sf := mustParseSF2(t, buildTestSF2(t, baseGenerators(), mods, nil))

	renderTail := func(moveWheel bool) float64 {
		settings := NewSynthesizerSettings(44100)
		s, _ := NewSynthesizer(sf, settings)
		s.NoteOn(0, 60, 100)
		const n = 44100
		half := n / 2
		left := make([]float32, n)
		right := make([]float32, n)
		s.Render(left[:half], right[:half])
		if moveWheel {
			s.ProcessMidiMessage(0, 0xB0, 0x01, 127)
		}
		s.Render(left[half:], right[half:])
		return rmsOf(left[half:])
	}

	steady := renderTail(false)
	moved := renderTail(true)
	if !(moved > steady*1.05) {
		t.Fatalf("mid-note CC1 change had no effect on the held note: steady=%v moved=%v", steady, moved)
	}
}

// Multiple modulators on the same destination are summed. Two equal
// attenuation records must attenuate more than one of them alone.
func TestModulator_SameDestinationSums(t *testing.T) {
	one := []testMod{{testSrcVelocityDec, 300, gen_InitialAttenuation, 0, modTransformLinear}}
	two := []testMod{
		{testSrcVelocityDec, 300, gen_InitialAttenuation, 0, modTransformLinear},
		{testSrcVelocityDec, 300, gen_InitialAttenuation, 0, modTransformLinear},
	}
	sfOne := mustParseSF2(t, buildTestSF2(t, baseGenerators(), one, nil))
	sfTwo := mustParseSF2(t, buildTestSF2(t, baseGenerators(), two, nil))

	rmsOne := render(t, sfOne, 100, -1)
	rmsTwo := render(t, sfTwo, 100, -1)
	if !(rmsTwo < rmsOne) {
		t.Fatalf("same-destination modulators were not summed: one=%v two=%v", rmsOne, rmsTwo)
	}
}

// Preset-layer (pmod) and instrument-layer (imod) modulators on the same
// destination must both apply, following the SF2 hierarchy.
func TestModulator_PresetAndInstrumentLayers(t *testing.T) {
	im := []testMod{{testSrcVelocityDec, 300, gen_InitialAttenuation, 0, modTransformLinear}}
	pm := []testMod{{testSrcVelocityDec, 300, gen_InitialAttenuation, 0, modTransformLinear}}

	plain := mustParseSF2(t, buildTestSF2(t, baseGenerators(), nil, nil))
	instOnly := mustParseSF2(t, buildTestSF2(t, baseGenerators(), im, nil))
	both := mustParseSF2(t, buildTestSF2(t, baseGenerators(), im, pm))

	rmsPlain := render(t, plain, 100, -1)
	rmsInst := render(t, instOnly, 100, -1)
	rmsBoth := render(t, both, 100, -1)
	if !(rmsBoth < rmsInst && rmsInst < rmsPlain) {
		t.Fatalf("layer composition wrong: plain=%v inst=%v both=%v", rmsPlain, rmsInst, rmsBoth)
	}
}

// Task 2: every record outside the bounded subset must be ignored rather
// than reinterpreted as a supported type. Each case renders identically to
// a SoundFont containing no modulator records.
func TestModulator_UnsupportedRecordsIgnored(t *testing.T) {
	cases := map[string]testMod{
		// Bipolar source (polarity bit set).
		"bipolar source": {testSrcCC1Inc | modSrcPolarityMask, 100, gen_InitialAttenuation, 0, 0},
		// Concave curve (curve type 1).
		"concave curve": {testSrcVelocityDec | 0x0400, 100, gen_InitialAttenuation, 0, 0},
		// Switch curve (curve type 3).
		"switch curve": {testSrcVelocityDec | 0x0C00, 100, gen_InitialAttenuation, 0, 0},
		// Unsupported general source (key number, index 2).
		"key source": {0x0002, 100, gen_InitialAttenuation, 0, 0},
		// Unsupported continuous controller (CC7 volume).
		"cc7 source": {0x0087, 100, gen_InitialAttenuation, 0, 0},
		// Unsupported destination (pan, generator 17).
		"pan destination": {testSrcCC1Inc, 100, gen_Pan, 0, 0},
		// Unsupported destination (vibrato LFO to pitch, generator 5).
		"pitch destination": {testSrcCC1Inc, 100, gen_ModulationLfoToPitch, 0, 0},
		// Modulated amount (non-zero amount source).
		"modulated amount": {testSrcCC1Inc, 100, gen_InitialAttenuation, testSrcVelocityInc, 0},
		// Absolute-value transform.
		"abs transform": {testSrcCC1Inc, 100, gen_InitialAttenuation, 0, modTransformAbsoluteValue},
		// Negative target index (encoded as unsigned 0xFFFF would collide
		// with the source word; instead use an unused-but-valid high index).
		"out of range destination": {testSrcCC1Inc, 100, 60, 0, 0},
	}

	plain := mustParseSF2(t, buildTestSF2(t, baseGenerators(), nil, nil))
	want := render(t, plain, 100, 127)

	for name, mod := range cases {
		t.Run(name, func(t *testing.T) {
			sf := mustParseSF2(t, buildTestSF2(t, baseGenerators(), []testMod{mod}, nil))
			if got := render(t, sf, 100, 127); got != want {
				t.Fatalf("unsupported record %q was applied: got=%v want=%v", name, got, want)
			}
		})
	}
}

// A supported record embedded among unsupported ones must still take effect
// (positional parsing must not corrupt neighboring records).
func TestModulator_SupportedAmidUnsupported(t *testing.T) {
	mods := []testMod{
		{0x0002, 999, gen_Pan, 0, 0}, // ignored: source & destination
		{testSrcVelocityDec, 400, gen_InitialAttenuation, 0, modTransformLinear},          // applied
		{testSrcCC1Inc | modSrcPolarityMask, 999, gen_InitialFilterCutoffFrequency, 0, 0}, // ignored: bipolar
	}
	sf := mustParseSF2(t, buildTestSF2(t, baseGenerators(), mods, nil))
	plain := mustParseSF2(t, buildTestSF2(t, baseGenerators(), nil, nil))
	if got := render(t, sf, 100, -1); !(got < render(t, plain, 100, -1)) {
		t.Fatalf("supported modulator amid invalid ones was not applied: got=%v", got)
	}
}

// Task 2: a malformed modulator chunk (bad byte length) must be rejected
// with an error rather than silently producing a broken SoundFont.
func TestModulator_BadRecordLengthRejected(t *testing.T) {
	good := buildTestSF2(t, baseGenerators(),
		[]testMod{{testSrcVelocityDec, 100, gen_InitialAttenuation, 0, 0}}, nil)

	// Locate the imod chunk and corrupt its declared size.
	idx := bytes.Index(good, []byte("imod"))
	if idx < 0 {
		t.Fatal("imod chunk not found")
	}
	bad := make([]byte, len(good))
	copy(bad, good)
	bad[idx+4] = bad[idx+4] + 7 // size no longer a multiple of 10

	if _, err := NewSoundFont(bytes.NewReader(bad)); err == nil {
		t.Fatal("expected an error for a malformed modulator list, got nil")
	}
}

// Task 2: out-of-range numeric amounts are handled deterministically. A
// negative attenuation amount must be clamped (it must never boost the
// signal beyond the plain timbre), and extreme cutoff amounts must not
// produce NaN/Inf.
func TestModulator_BoundsAreDeterministic(t *testing.T) {
	// Negative attenuation (increasing velocity source): must clamp away.
	negAtten := []testMod{{testSrcVelocityInc, -500, gen_InitialAttenuation, 0, 0}}
	sfNeg := mustParseSF2(t, buildTestSF2(t, baseGenerators(), negAtten, nil))
	plain := mustParseSF2(t, buildTestSF2(t, baseGenerators(), nil, nil))
	if got := render(t, sfNeg, 100, -1); got != render(t, plain, 100, -1) {
		t.Fatalf("negative attenuation was not clamped to zero: got=%v plain=%v",
			got, render(t, plain, 100, -1))
	}

	// Extreme cutoff amount in both directions must stay finite and audible.
	for _, amount := range []int16{32767, -32767} {
		cut := []testMod{{testSrcCC1Inc, amount, gen_InitialFilterCutoffFrequency, 0, 0}}
		sf := mustParseSF2(t, buildTestSF2(t, baseGenerators(), cut, nil))
		got := render(t, sf, 100, 127)
		if math.IsNaN(got) || math.IsInf(got, 0) {
			t.Fatalf("cutoff amount %d produced non-finite output %v", amount, got)
		}
	}
}

// Direct unit tests for the record validator's bit-level decisions.
func TestParseModulator(t *testing.T) {
	ok := func(m testMod, wantKind uint8, wantDest uint16) {
		t.Helper()
		got := parseModulator(m.source, m.amount, m.destination, m.amountSource, m.transform)
		if !got.supported || got.sourceKind != wantKind || got.destination != wantDest {
			t.Fatalf("expected supported kind=%d dest=%d, got %+v", wantKind, wantDest, got)
		}
	}
	reject := func(name string, m testMod) {
		t.Helper()
		if got := parseModulator(m.source, m.amount, m.destination, m.amountSource, m.transform); got.supported {
			t.Fatalf("case %q should have been rejected, got %+v", name, got)
		}
	}

	ok(testMod{testSrcVelocityDec, 100, gen_InitialAttenuation, 0, 0}, modSourceVelocity, gen_InitialAttenuation)
	ok(testMod{testSrcCC1Inc, 200, gen_InitialFilterCutoffFrequency, 0, 0}, modSourceCC1, gen_InitialFilterCutoffFrequency)

	// The all-zero terminator is never a modulator.
	reject("terminator", testMod{0, 0, 0, 0, 0})
	reject("bipolar", testMod{testSrcCC1Inc | modSrcPolarityMask, 1, gen_InitialAttenuation, 0, 0})
	reject("nonlinear", testMod{testSrcCC1Inc | modSrcTypeMask, 1, gen_InitialAttenuation, 0, 0})
	reject("amount source", testMod{testSrcCC1Inc, 1, gen_InitialAttenuation, testSrcVelocityInc, 0})
	reject("transform", testMod{testSrcCC1Inc, 1, gen_InitialAttenuation, 0, modTransformAbsoluteValue})
	reject("bad source", testMod{0x0002, 1, gen_InitialAttenuation, 0, 0})
	reject("bad destination", testMod{testSrcCC1Inc, 1, gen_Pan, 0, 0})
}
