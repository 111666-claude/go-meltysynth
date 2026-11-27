package meltysynth

import (
	"math"
	"testing"
)

// newTestSynthesizer builds a minimal synthesizer without a SoundFont, which
// is enough to drive oscillators directly (only the sample rate and
// interpolation mode are read during oscillator use).
func newTestSynthesizer(t *testing.T, mode int32) *Synthesizer {
	t.Helper()
	return &Synthesizer{
		SampleRate:        44100,
		InterpolationMode: mode,
	}
}

// TestOscillator_InterpolationModes_Acceptance covers the acceptance sample
// [0, 1, 0, 0]: at the half position between the middle two sample points the
// Catmull-Rom mode must yield 0.5625, while linear interpolation yields 0.5.
func TestOscillator_InterpolationModes_Acceptance(t *testing.T) {
	// The acceptance sample [0, 1, 0, 0]. Full-scale positive values are
	// represented by int16 max, so normalized values map 1:1.
	data := []int16{0, 32767, 0, 0}
	const start, end int32 = 0, 4
	block := make([]float32, 1)

	// Position 1.5: the half position between the middle two sample points
	// (samples 1 and 2). All four spline points lie inside the declared sample
	// interval, so no boundary clamping affects the result.
	pos15_fp := int64(1)<<fracBits + fracUnit/2

	// --- Linear mode: half position between 1 and 0 gives 0.5. ---
	lin := newOscillator(newTestSynthesizer(t, InterpolationLinear))
	lin.start(data, loop_NoLoop, 44100, start, end, 0, 0, 60, 0, 0, 100)
	lin.position_fp = pos15_fp
	if !lin.fillBlock(block, 1.0) {
		t.Fatal("linear oscillator ended unexpectedly")
	}
	// int16 full scale is 32767 while normalization divides by 32768.
	linearWant := 0.5 * float64(32767) / 32768
	if got := float64(block[0]); math.Abs(got-linearWant) > 1e-5 {
		t.Fatalf("linear half-position: expected %v, got %v", linearWant, got)
	}

	// --- Catmull-Rom mode: the four points (0, 1, 0, 0) give 0.5625 at 1.5. ---
	cub := newOscillator(newTestSynthesizer(t, InterpolationCatmullRom))
	cub.start(data, loop_NoLoop, 44100, start, end, 0, 0, 60, 0, 0, 100)
	cub.position_fp = pos15_fp
	if !cub.fillBlock(block, 1.0) {
		t.Fatal("Catmull-Rom oscillator ended unexpectedly")
	}
	cubicWant := 0.5625 * float64(32767) / 32768
	if got := float64(block[0]); math.Abs(got-cubicWant) > 1e-5 {
		t.Fatalf("Catmull-Rom half-position: expected %v, got %v", cubicWant, got)
	}
}

// TestOscillator_LinearModeUnchanged verifies that the default linear mode
// reproduces the original two-point, fixed-point arithmetic sample for sample.
func TestOscillator_LinearModeUnchanged(t *testing.T) {
	// SoundFont sample data always carries one extra sample point after the
	// declared sample end (the smpl chunk is padded with 46 zero samples),
	// which the linear path reads as x2 at the last position.
	samples := []int16{1234, -5678, 9012, -3456, 7890, -123, 4567, -8901, 0}
	const start int32 = 0
	end := int32(len(samples)) - 1
	data := samples
	block := make([]float32, 20)

	lin := newOscillator(newTestSynthesizer(t, InterpolationLinear))
	lin.start(data, loop_NoLoop, 44100, start, end, 0, 0, 60, 0, 0, 100)
	lin.fillBlock(block, 1.0/3.0)

	// Independent reimplementation of the original fixed-point linear formula.
	var position_fp int64
	var stepRatio float64 = float64(fracUnit) / 3.0
	step_fp := int64(stepRatio)
	for i := 0; i < len(block); i++ {
		index := int32(position_fp >> fracBits)
		if index >= end {
			if block[i] != 0 {
				t.Fatalf("sample %d past the end must be zero, got %v", i, block[i])
			}
			continue
		}
		x1 := int64(data[index])
		x2 := int64(data[index+1])
		a_fp := position_fp & (fracUnit - 1)
		want := fpToSample * float32((x1<<fracBits)+a_fp*(x2-x1))
		if block[i] != want {
			t.Fatalf("linear output at sample %d changed: expected %v, got %v", i, want, block[i])
		}
		position_fp += step_fp
	}
}

// TestOscillator_CatmullRom_IntegerPositions checks that at integer sample
// positions the spline passes exactly through the sample points.
func TestOscillator_CatmullRom_IntegerPositions(t *testing.T) {
	data := []int16{-10000, 20000, -30000, 5000, 25000, -15000}
	const start int32 = 0
	end := int32(len(data))
	block := make([]float32, len(data))

	cub := newOscillator(newTestSynthesizer(t, InterpolationCatmullRom))
	cub.start(data, loop_NoLoop, 44100, start, end, 0, 0, 60, 0, 0, 100)
	if !cub.fillBlock(block, 1.0) {
		t.Fatal("oscillator ended unexpectedly")
	}
	for i := 0; i < len(data); i++ {
		want := float64(data[i]) / 32768
		if got := float64(block[i]); math.Abs(got-want) > 1e-6 {
			t.Fatalf("integer position %d: expected %v, got %v", i, want, got)
		}
	}
}

// TestOscillator_CatmullRom_NoLoopBounds hammers the non-looping cubic path
// with extreme but legal playback ratios and checks that every output is
// finite and that no index can escape the instrument's sample interval.
func TestOscillator_CatmullRom_NoLoopBounds(t *testing.T) {
	ratios := []float64{0.0, 1e-9, 0.25, 1.0, 3.999, 100.0, 1e6}
	lengths := []int32{1, 2, 3, 4, 8}

	for _, n := range lengths {
		data := make([]int16, n)
		for i := range data {
			data[i] = int16((i*9973 - 16000) & 0xFFFF)
		}

		for _, ratio := range ratios {
			block := make([]float32, 128)
			cub := newOscillator(newTestSynthesizer(t, InterpolationCatmullRom))
			cub.start(data, loop_NoLoop, 44100, 0, n, 0, 0, 60, 0, 0, 100)

			alive := cub.fillBlock(block, ratio)
			for i, v := range block {
				if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
					t.Fatalf("non-finite output (n=%d, ratio=%v, sample=%d)", n, ratio, i)
				}
			}

			// With ratio 0 the position never advances, so the whole block is
			// rendered; every other ratio must terminate cleanly as well.
			if ratio == 0 && !alive {
				t.Fatalf("ratio 0 must keep the oscillator alive (n=%d)", n)
			}
		}
	}
}

// TestOscillator_CatmullRom_NonFiniteRatio checks the defensive handling of a
// non-finite playback ratio: the step collapses to zero instead of corrupting
// the fixed-point position.
func TestOscillator_CatmullRom_NonFiniteRatio(t *testing.T) {
	data := []int16{1000, 2000, 3000, 4000}
	block := make([]float32, 8)

	for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		cub := newOscillator(newTestSynthesizer(t, InterpolationCatmullRom))
		cub.start(data, loop_NoLoop, 44100, 0, 4, 0, 0, 60, 0, 0, 100)
		if !cub.fillBlock(block, bad) {
			t.Fatal("non-finite ratio should not terminate the oscillator")
		}
		want := float32(data[0]) / 32768
		for i, v := range block {
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				t.Fatalf("non-finite output for ratio %v", bad)
			}
			if v != want {
				t.Fatalf("ratio %v must hold the first sample, sample %d: expected %v, got %v", bad, i, want, v)
			}
		}
	}
}

// TestOscillator_CatmullRom_LoopSeam checks periodic wrapping at the loop
// seam, including the shortest possible (single-sample) loop, and verifies
// that indices never leave the loop interval or touch neighboring samples.
func TestOscillator_CatmullRom_LoopSeam(t *testing.T) {
	// Guard samples before and after the loop carry a distinctive value; a
	// boundary bug would leak them into the output.
	const guard int16 = -32000
	data := []int16{guard, 1000, 2000, 3000, 4000, guard, guard}
	const startLoop, endLoop int32 = 1, 5

	block := make([]float32, 256)
	cub := newOscillator(newTestSynthesizer(t, InterpolationCatmullRom))
	cub.start(data, loop_Continuous, 44100, 1, 5, startLoop, endLoop, 60, 0, 0, 100)
	if !cub.fillBlock(block, 0.37) {
		t.Fatal("looping oscillator must not terminate")
	}

	min := float32(data[startLoop]) / 32768
	max := float32(data[endLoop-1]) / 32768
	// Overshoot can extend about 12.5% beyond the extrema, but must stay
	// finite and nowhere near the guard value (-32000/32768 ~= -0.977).
	for i, v := range block {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			t.Fatalf("non-finite loop output at sample %d", i)
		}
		if v < min-0.2 || v > max+0.2 {
			t.Fatalf("loop output %v at sample %d escaped the spline's overshoot bound", v, i)
		}
		if v <= float32(guard)/32768+0.1 {
			t.Fatalf("guard sample leaked into loop output at sample %d: %v", i, v)
		}
	}

	// A single-sample loop is constant regardless of fraction or wrapping:
	// all four spline points map to the same sample, so the result equals it
	// up to floating-point summation rounding.
	single := []int16{guard, 7777, guard}
	singleBlock := make([]float32, 16)
	singleOsc := newOscillator(newTestSynthesizer(t, InterpolationCatmullRom))
	singleOsc.start(single, loop_Continuous, 44100, 1, 2, 1, 2, 60, 0, 0, 100)
	if !singleOsc.fillBlock(singleBlock, 0.9) {
		t.Fatal("single-sample loop must not terminate")
	}
	want := float32(7777) / 32768
	for i, v := range singleBlock {
		if math.Abs(float64(v-want)) > 1e-6 {
			t.Fatalf("single-sample loop sample %d: expected %v, got %v", i, want, v)
		}
	}
}

// TestOscillator_CatmullRom_LoopMatchesNoLoopInside checks that, at interior
// positions far from the sample start, the looping and non-looping cubic
// paths compute the same spline value for identical positions and surrounding
// data (the non-looping path clamps points before the sample start, so the
// first couple of positions are intentionally excluded).
func TestOscillator_CatmullRom_LoopMatchesNoLoopInside(t *testing.T) {
	data := []int16{500, -1500, 2500, -3500, 4500, -5500, 6500, -7500, 8500, -9500}
	const start int32 = 0
	end := int32(len(data)) - 1
	block := make([]float32, 8)

	noLoop := newOscillator(newTestSynthesizer(t, InterpolationCatmullRom))
	noLoop.start(data, loop_NoLoop, 44100, start, end, 0, 0, 60, 0, 0, 100)
	// Advance past the first two sample points so all four spline points are
	// strictly inside the sample and identical under both boundary policies.
	noLoop.position_fp = int64(2) << fracBits
	if !noLoop.fillBlock(block, 0.5) {
		t.Fatal("non-looping oscillator ended unexpectedly")
	}

	// The loop spans the whole sample; periodic wrapping at interior points
	// resolves to the same indices as ordinary indexing.
	looped := newOscillator(newTestSynthesizer(t, InterpolationCatmullRom))
	looped.start(data, loop_Continuous, 44100, start, end, start, end, 60, 0, 0, 100)
	looped.position_fp = int64(2) << fracBits
	loopBlock := make([]float32, 8)
	if !looped.fillBlock(loopBlock, 0.5) {
		t.Fatal("looping oscillator ended unexpectedly")
	}

	for i := 0; i < len(block); i++ {
		if block[i] != loopBlock[i] {
			t.Fatalf("interior sample %d differs between loop and no-loop paths: %v vs %v", i, block[i], loopBlock[i])
		}
	}
}

// TestOscillator_CatmullRom_OvershootBound verifies the documented spline
// overshoot: a single positive impulse may overshoot by at most 1/8 = 0.125
// in normalized amplitude, and never produces a non-finite value.
func TestOscillator_CatmullRom_OvershootBound(t *testing.T) {
	data := []int16{0, 0, 32767, 0, 0, 0}
	const start int32 = 0
	end := int32(len(data))
	block := make([]float32, 256)

	cub := newOscillator(newTestSynthesizer(t, InterpolationCatmullRom))
	cub.start(data, loop_NoLoop, 44100, start, end, 0, 0, 60, 0, 0, 100)
	if !cub.fillBlock(block, 0.1) {
		t.Fatal("oscillator ended unexpectedly")
	}

	const bound = 1.0 + 1.0/8.0 + 1e-6
	for i, v := range block {
		fv := float64(v)
		if math.IsNaN(fv) || math.IsInf(fv, 0) {
			t.Fatalf("non-finite output at sample %d", i)
		}
		if math.Abs(fv) > bound {
			t.Fatalf("output %v at sample %d exceeds the Catmull-Rom overshoot bound %v", v, i, bound)
		}
	}
}
