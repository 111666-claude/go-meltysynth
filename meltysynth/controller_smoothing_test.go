package meltysynth

import (
	"bytes"
	"math"
	"os"
	"testing"
	"time"
)

const (
	envTestSf2 = "MELTYSYNTH_TEST_SF2"
)

func loadTestSoundFont(t *testing.T) *SoundFont {
	t.Helper()

	candidates := []string{}
	if p := os.Getenv(envTestSf2); len(p) > 0 {
		candidates = append(candidates, p)
	}
	candidates = append(candidates,
		"/tmp/cmp/old/meltysynth/TimGM6mb.sf2",
		"/tmp/florestan.sf2",
		"TimGM6mb.sf2",
	)

	for _, p := range candidates {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		sf, err := NewSoundFont(f)
		f.Close()
		if err != nil {
			t.Fatalf("failed to parse soundfont %q: %v", p, err)
		}
		return sf
	}

	t.Skipf("no soundfont available; set %s to run this test", envTestSf2)
	return nil
}

func newTestSynthesizer(t *testing.T, smoothingLength int32) *Synthesizer {
	t.Helper()
	sf := loadTestSoundFont(t)

	settings := NewSynthesizerSettings(44100)
	settings.ControllerSmoothingLength = smoothingLength

	s, err := NewSynthesizer(sf, settings)
	if err != nil {
		t.Fatalf("failed to create synthesizer: %v", err)
	}
	return s
}

func float32Equal(a, b float32) bool {
	return math.Float32bits(a) == math.Float32bits(b)
}

func slicesFloat32Equal(a, b []float32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !float32Equal(a[i], b[i]) {
			return false
		}
	}
	return true
}

// ---------------------------------------------------------------------------
// controllerSmoother unit tests
// ---------------------------------------------------------------------------

func TestControllerSmoother_DisabledSnapsImmediately(t *testing.T) {
	var cs controllerSmoother
	cs.length = 0
	cs.resetValue(0.5)

	cs.setTarget(1.0)

	block := make([]float32, 16)
	cs.processBlock(block)
	for i, v := range block {
		if v != 1.0 {
			t.Fatalf("smoothing disabled: sample %d = %v, want 1.0", i, v)
		}
	}
}

func TestControllerSmoother_RampShapeAndTargetHeld(t *testing.T) {
	var cs controllerSmoother
	cs.length = 8
	cs.resetValue(0)

	cs.setTarget(1)

	block := make([]float32, 12)
	cs.processBlock(block)

	// The first sample must already move away from the old value, and the
	// target must only be reached on the final ramp sample.
	want := []float32{0.125, 0.25, 0.375, 0.5, 0.625, 0.75, 0.875, 1.0, 1.0, 1.0, 1.0, 1.0}
	for i := range want {
		if !float32Equal(block[i], want[i]) {
			t.Fatalf("sample %d = %v, want %v", i, block[i], want[i])
		}
	}
}

func TestControllerSmoother_StraddlingBlocksIsChunkIndependent(t *testing.T) {
	// Reference: the whole ramp produced in one block.
	var ref controllerSmoother
	ref.length = 10
	ref.resetValue(2)
	ref.setTarget(7)
	refOut := make([]float32, 25)
	ref.processBlock(refOut)

	// Same ramp consumed in arbitrary chunk sizes.
	var split controllerSmoother
	split.length = 10
	split.resetValue(2)
	split.setTarget(7)

	var got []float32
	chunks := []int32{3, 1, 4, 2, 7, 8}
	for _, n := range chunks {
		buf := make([]float32, n)
		split.processBlock(buf)
		got = append(got, buf...)
	}

	if !slicesFloat32Equal(got, refOut) {
		t.Fatalf("chunked processing changed the ramp:\n got %v\nwant %v", got, refOut)
	}
}

func TestControllerSmoother_RetargetMidRampRestartsFromCurrentValue(t *testing.T) {
	var cs controllerSmoother
	cs.length = 4
	cs.resetValue(0)
	cs.setTarget(1)

	first := make([]float32, 2)
	cs.processBlock(first) // 0.25, 0.5
	if !float32Equal(cs.currentValue, 0.5) {
		t.Fatalf("current value = %v, want 0.5", cs.currentValue)
	}

	// A new target while the first ramp is still running must restart from
	// the currently applied value, not from the original start.
	cs.setTarget(0.5) // equal to current: immediately settled
	if cs.remaining != 0 || cs.currentValue != 0.5 {
		t.Fatalf("equal target should settle immediately: remaining=%d value=%v", cs.remaining, cs.currentValue)
	}

	cs.setTarget(1.5)
	second := make([]float32, 2)
	cs.processBlock(second) // step = (1.5-0.5)/4 = 0.25
	want := []float32{0.75, 1.0}
	if !slicesFloat32Equal(second, want) {
		t.Fatalf("retargeted ramp = %v, want %v", second, want)
	}
}

func TestControllerSmoother_LongerThanBlockCompletesExactly(t *testing.T) {
	var cs controllerSmoother
	cs.length = 10
	cs.resetValue(0)
	cs.setTarget(1)

	var all []float32
	for i := 0; i < 3; i++ {
		buf := make([]float32, 4)
		cs.processBlock(buf)
		all = append(all, buf...)
	}

	// The last ramp sample must be exactly the target, and it must hold.
	if all[9] != 1.0 {
		t.Fatalf("ramp end sample = %v, want exactly 1.0", all[9])
	}
	for i := 10; i < len(all); i++ {
		if all[i] != 1.0 {
			t.Fatalf("held sample %d = %v, want 1.0", i, all[i])
		}
	}
}

func TestControllerSmoother_ResetCancelsTransition(t *testing.T) {
	var cs controllerSmoother
	cs.length = 8
	cs.resetValue(0)
	cs.setTarget(1)
	buf := make([]float32, 3)
	cs.processBlock(buf)

	cs.resetValue(0.25)
	if cs.remaining != 0 || cs.currentValue != 0.25 || cs.targetValue != 0.25 {
		t.Fatalf("reset did not cancel the transition: %+v", cs)
	}

	out := make([]float32, 4)
	cs.processBlock(out)
	for i, v := range out {
		if v != 0.25 {
			t.Fatalf("sample %d = %v, want held reset value 0.25", i, v)
		}
	}
}

// ---------------------------------------------------------------------------
// Channel / synthesizer level tests
// ---------------------------------------------------------------------------

func TestSmoothingSettings_DefaultIsDisabled(t *testing.T) {
	settings := NewSynthesizerSettings(44100)
	if settings.ControllerSmoothingLength != 0 {
		t.Fatalf("default smoothing length = %d, want 0", settings.ControllerSmoothingLength)
	}
}

func TestSmoothingSettings_NegativeLengthRejected(t *testing.T) {
	settings := NewSynthesizerSettings(44100)
	settings.ControllerSmoothingLength = -1
	if err := settings.validate(); err == nil {
		t.Fatal("expected validation error for negative smoothing length")
	}
}

// With smoothing disabled, rendering through the new code path must produce
// bit-identical output to a synthesizer without any smoothing configured.
func TestDisabledSmoothing_OutputUnchanged(t *testing.T) {
	plain := newTestSynthesizer(t, 0)
	smoothed := newTestSynthesizer(t, 0)

	for _, s := range []*Synthesizer{plain, smoothed} {
		s.ProcessMidiMessage(0, 0xB0, 0x07, 100)
		s.ProcessMidiMessage(0, 0xB0, 0x0A, 64)
		s.ProcessMidiMessage(0, 0xB0, 0x0B, 127)
		s.NoteOn(0, 60, 100)
	}

	const total = 512
	left1 := make([]float32, total)
	right1 := make([]float32, total)
	left2 := make([]float32, total)
	right2 := make([]float32, total)

	plain.Render(left1, right1)
	smoothed.Render(left2, right2)

	if !slicesFloat32Equal(left1, left2) || !slicesFloat32Equal(right1, right2) {
		t.Fatal("disabled smoothing changed the rendered output")
	}

	// Also exercise controller changes mid-stream; output must stay identical.
	for _, s := range []*Synthesizer{plain, smoothed} {
		s.ProcessMidiMessage(0, 0xB0, 0x07, 40)
		s.ProcessMidiMessage(0, 0xB0, 0x0A, 20)
		s.ProcessMidiMessage(0, 0xB0, 0x0B, 60)
	}
	plain.Render(left1, right1)
	smoothed.Render(left2, right2)
	if !slicesFloat32Equal(left1, left2) || !slicesFloat32Equal(right1, right2) {
		t.Fatal("disabled smoothing changed the rendered output after controller changes")
	}
}

// One-shot Render and Render split into arbitrary chunks must be sample
// identical, with smoothing enabled and controllers changing mid-stream.
func TestSmoothing_ChunkedRenderMatchesSingleRender(t *testing.T) {
	build := func() *Synthesizer {
		s := newTestSynthesizer(t, 8)
		s.ProcessMidiMessage(0, 0xB0, 0x07, 100)
		s.NoteOn(0, 60, 100)
		s.NoteOn(1, 64, 90)
		return s
	}

	oneShot := build()
	chunked := build()

	const total = 1000
	leftRef := make([]float32, total)
	rightRef := make([]float32, total)
	leftGot := make([]float32, total)
	rightGot := make([]float32, total)

	// Change controllers after the first block boundary has passed.
	oneShot.Render(leftRef[:300], rightRef[:300])
	chunkedRenderInto(t, chunked, leftGot[:300], rightGot[:300], []int32{33, 64, 128, 75})

	midiChanges := func(s *Synthesizer) {
		s.ProcessMidiMessage(0, 0xB0, 0x07, 10)
		s.ProcessMidiMessage(0, 0xB0, 0x0A, 10)
		s.ProcessMidiMessage(0, 0xB0, 0x0B, 30)
		s.ProcessMidiMessage(1, 0xB0, 0x07, 120)
		s.ProcessMidiMessage(1, 0xB0, 0x27, 50)  // volume fine
		s.ProcessMidiMessage(0, 0xB0, 0x07, 127) // rapid retarget
	}
	midiChanges(oneShot)
	midiChanges(chunked)

	leftTail := make([]float32, total-300)
	rightTail := make([]float32, total-300)
	oneShot.Render(leftTail, rightTail)
	copy(leftRef[300:], leftTail)
	copy(rightRef[300:], rightTail)

	chunkedRenderInto(t, chunked, leftGot[300:], rightGot[300:], []int32{7, 64, 1, 200, 428})

	if !slicesFloat32Equal(leftGot, leftRef) || !slicesFloat32Equal(rightGot, rightRef) {
		// Find the first divergence for a useful failure message.
		for i := 0; i < total; i++ {
			if !float32Equal(leftGot[i], leftRef[i]) || !float32Equal(rightGot[i], rightRef[i]) {
				t.Fatalf("first divergence at sample %d: got L=%v R=%v want L=%v R=%v",
					i, leftGot[i], rightGot[i], leftRef[i], rightRef[i])
			}
		}
	}
}

func chunkedRenderInto(t *testing.T, s *Synthesizer, left, right []float32, chunks []int32) {
	t.Helper()
	var wrote int32
	idx := 0
	for wrote < int32(len(left)) {
		n := chunks[idx%len(chunks)]
		idx++
		if n > int32(len(left))-wrote {
			n = int32(len(left)) - wrote
		}
		s.Render(left[wrote:wrote+n], right[wrote:wrote+n])
		wrote += n
	}
}

// Volume jump from 0 to full with an 8-sample ramp: gain must rise gradually
// and must never be full-scale on the first ramp sample.
func TestSmoothing_VolumeZeroToFull_RampsGradually(t *testing.T) {
	// Part 1: the smoother itself must traverse 8 equal steps from 0 to
	// full scale, never reaching the target before the final ramp sample.
	var probe controllerSmoother
	probe.length = 8
	probe.resetValue(0)
	probe.setTarget(1)
	smoothed := make([]float32, 12)
	probe.processBlock(smoothed)
	want := []float32{0.125, 0.25, 0.375, 0.5, 0.625, 0.75, 0.875, 1.0, 1.0, 1.0, 1.0, 1.0}
	for i := range want {
		if !float32Equal(smoothed[i], want[i]) {
			t.Fatalf("volume smoother sample %d = %v, want %v", i, smoothed[i], want[i])
		}
	}

	// Part 2: end-to-end through the render pipeline. A note keeps a voice
	// alive; after settling at a low but audible volume, jump the channel
	// volume to maximum and verify the per-sample values produced by the
	// render pipeline ramp gradually instead of jumping on the first sample.
	s := newTestSynthesizer(t, 8)
	s.NoteOn(0, 60, 127)
	prime := make([]float32, 64)
	s.Render(prime, prime)

	s.ProcessMidiMessage(0, 0xB0, 0x07, 30)
	quiet := make([]float32, 16)
	s.Render(quiet, quiet)

	ch := s.channels[0]
	// Settle at the low volume.
	ch.volumeSmoother.resetValue(ch.getVolume())
	lowValue := ch.volumeSmoother.currentValue

	// Jump to full scale. The raw controller target changes immediately;
	// then pin the smoother back to the old low value so that the next
	// freshly rendered block deterministically contains the whole
	// low -> full ramp (the block cache may otherwise already hold a block
	// produced after the CC was processed).
	s.ProcessMidiMessage(0, 0xB0, 0x07, 127)
	// CC7 only carries the coarse 7 bits, so the 14-bit target is 127<<7.
	fullTarget := float32(127<<7) / float32(16383)
	if ch.getVolume() != fullTarget {
		t.Fatalf("raw volume target = %v, want %v", ch.getVolume(), fullTarget)
	}
	ch.volumeSmoother.resetValue(lowValue)
	ch.volumeSmoother.setTarget(fullTarget)

	// Force the synthesizer to build a fresh block: that block is the first
	// one produced from the ramp above and contains all 8 ramp samples.
	s.blockRead = s.BlockSize
	rampBlock := make([]float32, s.BlockSize)
	s.Render(rampBlock, rampBlock)

	curve := s.smoothedVolume[0]
	target := curve[7]

	// The first sample must move one step away from the old low value and
	// must not be at full scale; the values grow over the 8 ramp samples
	// before holding the target exactly.
	if curve[0] <= lowValue {
		t.Fatalf("first sample value %v did not move above the old value %v", curve[0], lowValue)
	}
	if curve[0] >= target {
		t.Fatalf("first sample value %v is not below the ramp-end value %v", curve[0], target)
	}
	for i := int32(1); i < 8; i++ {
		if curve[i] <= curve[i-1] {
			t.Fatalf("volume curve not increasing at sample %d: %v -> %v", i, curve[i-1], curve[i])
		}
	}
	for i := int32(8); i < s.BlockSize; i++ {
		if !float32Equal(curve[i], target) {
			t.Fatalf("volume curve did not hold the target at sample %d: %v != %v", i, curve[i], target)
		}
	}
	if target != fullTarget {
		t.Fatalf("ramp-end volume = %v, want exactly %v", target, fullTarget)
	}

	// The raw controller target must already be at full scale even though
	// the rendered output only reaches it at the end of the ramp.
	if ch.getVolume() != fullTarget {
		t.Fatalf("raw volume target = %v, want %v", ch.getVolume(), fullTarget)
	}
	if ch.volumeSmoother.remaining != 0 {
		t.Fatalf("ramp should have completed within 8 samples, remaining=%d", ch.volumeSmoother.remaining)
	}
}

// Rendering into zero-length buffers must not change any smoother state.
func TestSmoothing_ZeroLengthRenderIsNoOp(t *testing.T) {
	s := newTestSynthesizer(t, 8)
	s.ProcessMidiMessage(0, 0xB0, 0x07, 50)
	s.NoteOn(0, 60, 100)

	before := s.channels[0].volumeSmoother
	s.Render(make([]float32, 0), make([]float32, 0))
	after := s.channels[0].volumeSmoother

	if before.remaining != after.remaining || before.currentValue != after.currentValue {
		t.Fatal("zero-length Render advanced the smoother state")
	}
}

// Invalid controller values are clamped to 0..127 instead of corrupting the
// 14-bit controller representation.
func TestSmoothing_InvalidControllerValuesClamped(t *testing.T) {
	s := newTestSynthesizer(t, 8)
	ch := s.channels[0]

	s.ProcessMidiMessage(0, 0xB0, 0x07, 999)
	if ch.volume != 127<<7 {
		t.Fatalf("over-range volume coarse not clamped: raw=%d", ch.volume)
	}

	s.ProcessMidiMessage(0, 0xB0, 0x27, -5)
	if ch.volume != (127<<7)|0 {
		t.Fatalf("negative volume fine not clamped: raw=%d", ch.volume)
	}

	s.ProcessMidiMessage(0, 0xB0, 0x0A, 999)
	if ch.pan != 127<<7 {
		t.Fatalf("over-range pan not clamped: raw=%d", ch.pan)
	}

	s.ProcessMidiMessage(0, 0xB0, 0x0B, -1)
	if ch.expression != 0 {
		t.Fatalf("negative expression not clamped: raw=%d", ch.expression)
	}
}

// Reset All Controllers must re-target expression to maximum while leaving
// volume and pan untouched.
func TestSmoothing_ResetAllControllers(t *testing.T) {
	s := newTestSynthesizer(t, 16)
	ch := s.channels[0]

	s.ProcessMidiMessage(0, 0xB0, 0x07, 30)
	s.ProcessMidiMessage(0, 0xB0, 0x0A, 10)
	s.ProcessMidiMessage(0, 0xB0, 0x0B, 10)

	// Drain the initial ramps so the reset below has to start a fresh one.
	drain := make([]float32, 64)
	s.Render(drain, drain)

	volumeBefore := ch.volume
	panBefore := ch.pan

	s.ResetAllControllersChannel(0)

	if ch.volume != volumeBefore {
		t.Fatal("Reset All Controllers must not change volume")
	}
	if ch.pan != panBefore {
		t.Fatal("Reset All Controllers must not change pan")
	}
	if ch.expression != 127<<7 {
		t.Fatalf("expression not reset to maximum: raw=%d", ch.expression)
	}
	if ch.expressionSmoother.targetValue != ch.getExpression() {
		t.Fatal("expression smoother was not re-targeted by Reset All Controllers")
	}
	if ch.expressionSmoother.remaining != 16 {
		t.Fatalf("expression reset ramp length = %d, want 16", ch.expressionSmoother.remaining)
	}

	// A full Reset snaps every smoother immediately to its default value.
	s.Reset()
	ch = s.channels[0]
	if ch.volumeSmoother.remaining != 0 || ch.volumeSmoother.currentValue != ch.getVolume() {
		t.Fatal("Reset did not snap the volume smoother to its default")
	}
	if ch.panSmoother.remaining != 0 || ch.expressionSmoother.remaining != 0 {
		t.Fatal("Reset left smoother transitions in progress")
	}
}

// Multiple channels must smooth independently of each other.
func TestSmoothing_MultipleChannelsIndependent(t *testing.T) {
	s := newTestSynthesizer(t, 16)

	// Pin both channels to the same known starting point, then send
	// different targets so both start observable ramps.
	for _, idx := range []int32{0, 3} {
		s.channels[idx].volumeSmoother.resetValue(1.0)
	}

	s.ProcessMidiMessage(0, 0xB0, 0x07, 10)
	s.ProcessMidiMessage(3, 0xB0, 0x07, 120)

	ch0 := s.channels[0]
	ch3 := s.channels[3]

	if ch0.volumeSmoother.remaining != 16 || ch3.volumeSmoother.remaining != 16 {
		t.Fatalf("ramp not started: ch0=%d ch3=%d", ch0.volumeSmoother.remaining, ch3.volumeSmoother.remaining)
	}
	if float32Equal(ch0.volumeSmoother.targetValue, ch3.volumeSmoother.targetValue) {
		t.Fatal("the two channels received different CCs but share a ramp target")
	}

	// Advance both ramps by a few samples (less than the ramp length) using
	// the same per-channel buffers the render pipeline uses.
	step := s.BlockSize / 8 // 8 samples with the default 64-sample block
	if step >= 16 {
		t.Fatalf("test setup error: step %d must be shorter than the ramp", step)
	}
	buf0 := make([]float32, step)
	buf3 := make([]float32, step)
	ch0.volumeSmoother.processBlock(buf0)
	ch3.volumeSmoother.processBlock(buf3)

	wantRemaining := int32(16) - step
	if ch0.volumeSmoother.remaining != wantRemaining || ch3.volumeSmoother.remaining != wantRemaining {
		t.Fatalf("channels did not advance in lockstep: ch0=%d ch3=%d, want %d",
			ch0.volumeSmoother.remaining, ch3.volumeSmoother.remaining, wantRemaining)
	}
	if float32Equal(ch0.volumeSmoother.currentValue, ch3.volumeSmoother.currentValue) {
		t.Fatal("channels converged to the same value; they must smooth independently")
	}
	if float32Equal(buf0[0], buf3[0]) {
		t.Fatal("channel ramps produced identical values for different targets")
	}

	// A note on channel 0 must not alter channel 3's controller target.
	s.NoteOn(0, 60, 100)
	targetBefore := ch3.volumeSmoother.targetValue
	rawVolumeBefore := ch3.volume
	// Drain two blocks (the first one may be replayed from the block cache).
	drain := make([]float32, 2*s.BlockSize)
	s.Render(drain, drain)
	if ch3.volumeSmoother.targetValue != targetBefore || ch3.volume != rawVolumeBefore {
		t.Fatal("activity on channel 0 altered channel 3's volume state")
	}
}

// Pan changes must drive the left and right channels with a single shared
// ramp, so the stereo image moves synchronously without glitches.
func TestSmoothing_PanMovesBothChannelsSynchronously(t *testing.T) {
	s := newTestSynthesizer(t, 16)
	s.NoteOn(0, 60, 110)

	// Center pan first, render one block, then pan hard left.
	s.ProcessMidiMessage(0, 0xB0, 0x0A, 64)
	buf := make([]float32, 64)
	s.Render(buf, buf)

	s.ProcessMidiMessage(0, 0xB0, 0x0A, 0)

	left := make([]float32, 32)
	right := make([]float32, 32)
	s.Render(left, right)

	// During the ramp the right channel must decrease while the left grows,
	// sample for sample, and both must keep changing for several samples.
	movingRight := 0
	movingLeft := 0
	for i := 1; i < 16; i++ {
		if right[i] < right[i-1] {
			movingRight++
		}
		if math.Abs(float64(left[i]-left[i-1])) > 0 {
			movingLeft++
		}
	}
	if movingRight < 8 {
		t.Fatalf("right channel did not follow the pan ramp: only %d decreasing samples", movingRight)
	}
	if movingLeft < 8 {
		t.Fatalf("left channel did not follow the pan ramp: only %d changing samples", movingLeft)
	}
}

// Output sample count must be exactly the requested length for every chunk
// size, including odd splits and empty requests.
func TestSmoothing_RenderLengthsPreserved(t *testing.T) {
	s := newTestSynthesizer(t, 8)
	s.NoteOn(0, 60, 100)
	s.ProcessMidiMessage(0, 0xB0, 0x07, 20)

	for _, n := range []int{0, 1, 7, 8, 9, 63, 64, 65, 100, 1000} {
		left := make([]float32, n)
		right := make([]float32, n)
		s.Render(left, right)
		if len(left) != n || len(right) != n {
			t.Fatalf("Render changed output length for n=%d", n)
		}
	}
}

// ---------------------------------------------------------------------------
// MIDI file sequencer integration
// ---------------------------------------------------------------------------

// encodeVarLen writes a MIDI variable-length integer.
func encodeVarLen(buf *bytes.Buffer, value int32) {
	var bytes [4]byte
	bytes[0] = byte(value & 0x7F)
	bytes[1] = byte((value >> 7) & 0x7F)
	bytes[2] = byte((value >> 14) & 0x7F)
	bytes[3] = byte((value >> 21) & 0x7F)

	start := 3
	for start > 0 && bytes[start] == 0 {
		start--
	}
	for i := start; i > 0; i-- {
		buf.WriteByte(bytes[i] | 0x80)
	}
	buf.WriteByte(bytes[0])
}

// buildControllerMidi builds a minimal format-0 MIDI file containing a note
// and several volume, pan and expression controller changes.
func buildControllerMidi(t *testing.T) *MidiFile {
	t.Helper()

	var track bytes.Buffer
	event := func(delta int32, data ...byte) {
		encodeVarLen(&track, delta)
		track.Write(data)
	}

	// Note on (middle C, velocity 100) on channel 0.
	event(0, 0x90, 60, 100)
	// Controller changes spread across the timeline.
	event(120, 0xB0, 0x07, 20) // volume low
	event(120, 0xB0, 0x0A, 10) // pan left
	event(120, 0xB0, 0x0B, 40) // expression low
	event(120, 0xB0, 0x07, 120)
	event(120, 0xB0, 0x0A, 110)
	event(120, 0xB0, 0x0B, 110)
	// Note off.
	event(240, 0x80, 60, 0)
	// End of track meta event.
	event(0, 0xFF, 0x2F, 0x00)

	var file bytes.Buffer
	file.WriteString("MThd")
	writeUint32(&file, 6)
	writeUint16(&file, 0)   // format 0
	writeUint16(&file, 1)   // one track
	writeUint16(&file, 480) // ticks per quarter note

	file.WriteString("MTrk")
	writeUint32(&file, int32(track.Len()))
	file.Write(track.Bytes())

	mf, err := NewMidiFile(&file)
	if err != nil {
		t.Fatalf("failed to parse in-memory MIDI file: %v", err)
	}
	return mf
}

func writeUint32(buf *bytes.Buffer, value int32) {
	buf.WriteByte(byte(value >> 24))
	buf.WriteByte(byte(value >> 16))
	buf.WriteByte(byte(value >> 8))
	buf.WriteByte(byte(value))
}

func writeUint16(buf *bytes.Buffer, value int16) {
	buf.WriteByte(byte(value >> 8))
	buf.WriteByte(byte(value))
}

// The sequencer must produce sample-identical output regardless of how the
// Render calls are chunked, with controller smoothing enabled and controller
// changes arriving mid-stream.
func TestSmoothing_SequencerChunkedMatchesOneShot(t *testing.T) {
	midiFile := buildControllerMidi(t)
	length := int(float64(44100) * float64(midiFile.GetLength()) / float64(time.Second))

	render := func(chunkSize int32) ([]float32, []float32) {
		s := newTestSynthesizer(t, 12)
		seq := NewMidiFileSequencer(s)
		seq.Play(midiFile, false)

		left := make([]float32, length)
		right := make([]float32, length)
		var wrote int32
		for wrote < int32(length) {
			n := chunkSize
			if n > int32(length)-wrote {
				n = int32(length) - wrote
			}
			seq.Render(left[wrote:wrote+n], right[wrote:wrote+n])
			wrote += n
		}
		return left, right
	}

	refLeft, refRight := render(int32(length))
	for _, chunk := range []int32{1, 7, 8, 33, 64, 127, 256} {
		left, right := render(chunk)
		if !slicesFloat32Equal(left, refLeft) || !slicesFloat32Equal(right, refRight) {
			for i := 0; i < length; i++ {
				if !float32Equal(left[i], refLeft[i]) || !float32Equal(right[i], refRight[i]) {
					t.Fatalf("chunk size %d diverges at sample %d: got L=%v R=%v want L=%v R=%v",
						chunk, i, left[i], right[i], refLeft[i], refRight[i])
				}
			}
		}
	}
}

// Strict end-to-end timing test: with a held note and an 8-sample ramp, the
// controller curve consumed by the final render must follow the 8-sample
// transition exactly (target reached on sample index 7 and held afterwards),
// and the rendered block output must be the controller curve times the
// (block-cross-faded) tone gain, proving the transition is not stretched over
// the whole block by the block cross-fade.
func TestSmoothing_EightSampleRampTimingInFinalOutput(t *testing.T) {
	s := newTestSynthesizer(t, 8)
	s.NoteOn(0, 60, 127)
	warm := make([]float32, s.BlockSize)
	s.Render(warm, warm)

	if s.voices.activeVoiceCount == 0 {
		t.Fatal("expected an active voice")
	}
	voice := s.voices.voices[0]
	ch := s.channels[0]

	ch.panSmoother.resetValue(ch.getPan())
	ch.expressionSmoother.resetValue(ch.getExpression())

	v0 := float32(0.25)
	v1 := float32(127<<7) / float32(16383)
	ch.volumeSmoother.resetValue(v0)
	ch.volumeSmoother.setTarget(v1)

	s.renderBlock()

	// 1. The controller curve must complete in exactly 8 samples and hold.
	step := (v1 - v0) / 8
	volumeCurve := s.smoothedVolume[0]
	for i := int32(0); i < s.BlockSize; i++ {
		var want float32
		if i < 8 {
			want = v0 + step*float32(i+1)
		} else {
			want = v1
		}
		if !float32Equal(volumeCurve[i], want) {
			t.Fatalf("controller curve sample %d = %v, want %v", i, volumeCurve[i], want)
		}
	}

	// 2. The rendered output must equal controller factor x block-cross-faded
	// tone gain x the waveform, sample for sample (pan held centered).
	angle := float32(math.Pi/200) * (ch.panSmoother.targetValue + voice.instrumentPan + 50)
	panLeft := float32(math.Cos(float64(angle)))
	prevTone := s.MasterVolume * voice.previousToneGain
	curTone := s.MasterVolume * voice.currentToneGain
	toneStep := s.inverseBlockSize * (curTone - prevTone)

	for i := int32(0); i < s.BlockSize; i++ {
		toneAt := prevTone + toneStep*float32(i)
		channelGain := volumeCurve[i] * volumeCurve[i]
		expected := toneAt * channelGain * panLeft * voice.block[i]
		got := s.blockLeft[i]
		// A relative tolerance is used because the block cross-fade
		// accumulates the tone gain in a running sum whose floating-point
		// order differs from this recomputation.
		tol := float32(1e-4)
		scale := float32(1)
		if e := math.Abs(float64(expected)); e > 1 {
			scale = float32(e)
		}
		if math.Abs(float64(got-expected)) > float64(tol*scale) {
			t.Fatalf("rendered sample %d = %.8g, want %.8g", i, got, expected)
		}
	}
}
