package meltysynth

import (
	"math"
)

// In this class, fixed-point numbers are used for speed-up.
// A fixed-point number is expressed by Int64, whose lower 24 bits represent the fraction part,
// and the rest represent the integer part.
// For clarity, fixed-point number variables have a suffix "_fp".

const fracBits int32 = 24
const fracUnit int64 = 1 << fracBits
const fpToSample float32 = float32(1) / float32(32768*fracUnit)

type oscillator struct {
	synthesizer      *Synthesizer
	data             []int16
	loopMode         int32
	sampleRate       int32
	sampleStart      int32
	sampleEnd        int32
	startLoop        int32
	endLoop          int32
	rootKey          int32
	tune             float32
	pitchChangeScale float32
	sampleRateRatio  float32
	looping          bool
	position_fp      int64

	// InterpolationLinear keeps the original two-point linear interpolation.
	// InterpolationCatmullRom uses a four-point Catmull-Rom spline instead.
	interpolationMode int32
}

func newOscillator(s *Synthesizer) *oscillator {
	result := new(oscillator)
	result.synthesizer = s
	result.interpolationMode = s.InterpolationMode
	return result
}

func (o *oscillator) start(data []int16, loopMode int32, sampleRate int32, start int32, end int32, startLoop int32, endLoop int32, rootKey int32, coarseTune int32, fineTune int32, scaleTuning int32) {
	o.data = data
	o.loopMode = loopMode
	o.sampleRate = sampleRate
	o.sampleStart = start
	o.sampleEnd = end
	o.startLoop = startLoop
	o.endLoop = endLoop
	o.rootKey = rootKey

	o.tune = float32(coarseTune) + float32(0.01)*float32(fineTune)
	o.pitchChangeScale = float32(0.01) * float32(scaleTuning)
	o.sampleRateRatio = float32(sampleRate) / float32(o.synthesizer.SampleRate)

	if loopMode == loop_NoLoop {
		o.looping = false
	} else {
		o.looping = true
	}

	o.position_fp = int64(start) << fracBits
}

func (o *oscillator) release() {
	if o.loopMode == loop_LoopUntilNoteOff {
		o.looping = false
	}
}

func (o *oscillator) process(block []float32, pitch float32) bool {
	pitchChange := o.pitchChangeScale*(pitch-float32(o.rootKey)) + o.tune
	pitchRatio := float64(o.sampleRateRatio) * math.Pow(float64(2), float64(pitchChange)/float64(12))
	return o.fillBlock(block, pitchRatio)
}

func (o *oscillator) fillBlock(block []float32, pitchRatio float64) bool {
	// pitchRatio comes from exponentiation of a finite pitch value, but guard
	// against non-finite input anyway so the fixed-point conversion below can
	// never produce a bogus step.
	if math.IsNaN(pitchRatio) || math.IsInf(pitchRatio, 0) {
		pitchRatio = 0
	}

	pitchRatio_fp := int64(float64(fracUnit) * pitchRatio)

	if o.looping {
		if o.interpolationMode == InterpolationCatmullRom {
			return o.fillBlock_CatmullRom_Continuous(block, pitchRatio_fp)
		}
		return o.fillBlock_Continuous(block, pitchRatio_fp)
	} else {
		if o.interpolationMode == InterpolationCatmullRom {
			return o.fillBlock_CatmullRom_NoLoop(block, pitchRatio_fp)
		}
		return o.fillBlock_NoLoop(block, pitchRatio_fp)
	}
}

func (o *oscillator) fillBlock_NoLoop(block []float32, pitchRatio_fp int64) bool {
	blockLength := len(block)

	for t := 0; t < blockLength; t++ {
		index := int32(o.position_fp >> fracBits)
		if index >= o.sampleEnd {
			if t > 0 {
				for i := t; i < blockLength; i++ {
					block[i] = 0
				}
				return true
			}
			return false
		}

		x1 := int64(o.data[index])
		x2 := int64(o.data[index+1])
		a_fp := o.position_fp & (fracUnit - 1)
		block[t] = fpToSample * float32((x1<<fracBits)+a_fp*(x2-x1))

		o.position_fp += pitchRatio_fp
	}

	return true
}

func (o *oscillator) fillBlock_Continuous(block []float32, pitchRatio_fp int64) bool {
	blockLength := len(block)

	startLoop_fp := int64(o.startLoop) << fracBits
	endLoop_fp := int64(o.endLoop) << fracBits

	loopLength := int32(o.endLoop - o.startLoop)
	loopLength_fp := int64(loopLength) << fracBits

	for t := 0; t < blockLength; t++ {
		// A modular wrap keeps the position inside the loop even when a
		// single step jumps over more than one loop length (extreme playback
		// ratios). A single subtraction would leave the position out of range
		// and make the sample read escape the instrument's loop interval.
		if o.position_fp >= endLoop_fp {
			o.position_fp = startLoop_fp + (o.position_fp-startLoop_fp)%loopLength_fp
		}

		index1 := int32(o.position_fp >> fracBits)
		index2 := index1 + 1

		if index2 >= o.endLoop {
			index2 -= loopLength
		}

		x1 := int64(o.data[index1])
		x2 := int64(o.data[index2])
		a_fp := o.position_fp & (fracUnit - 1)
		block[t] = fpToSample * float32((x1<<fracBits)+a_fp*(x2-x1))

		o.position_fp += pitchRatio_fp
	}

	return true
}

// fillBlock_CatmullRom_NoLoop is the four-point cubic counterpart of
// fillBlock_NoLoop. The sample step, pitch handling and output length are
// identical; only the per-sample interpolation differs.
func (o *oscillator) fillBlock_CatmullRom_NoLoop(block []float32, pitchRatio_fp int64) bool {
	blockLength := len(block)

	// Valid sample indices run from sampleStart up to sampleEnd - 1. The four
	// spline points are clamped to this interval, so playback never reads past
	// the end of the instrument's sample into the data of another instrument.
	lastIndex := o.sampleEnd - 1

	for t := 0; t < blockLength; t++ {
		index := int32(o.position_fp >> fracBits)
		if index >= o.sampleEnd {
			if t > 0 {
				for i := t; i < blockLength; i++ {
					block[i] = 0
				}
				return true
			}
			return false
		}

		i0 := index - 1
		if i0 < o.sampleStart {
			i0 = o.sampleStart
		}
		i1 := index
		i2 := index + 1
		if i2 > lastIndex {
			i2 = lastIndex
		}
		i3 := index + 2
		if i3 > lastIndex {
			i3 = lastIndex
		}

		block[t] = o.catmullRom(
			o.data[i0], o.data[i1], o.data[i2], o.data[i3],
			o.position_fp&(fracUnit-1),
		)

		o.position_fp += pitchRatio_fp
	}

	return true
}

// fillBlock_CatmullRom_Continuous is the four-point cubic counterpart of
// fillBlock_Continuous. Points crossing the loop seam are wrapped back into
// the loop interval, so the spline stays periodic at the seam.
func (o *oscillator) fillBlock_CatmullRom_Continuous(block []float32, pitchRatio_fp int64) bool {
	blockLength := len(block)

	startLoop_fp := int64(o.startLoop) << fracBits
	endLoop_fp := int64(o.endLoop) << fracBits

	loopLength := int32(o.endLoop - o.startLoop)
	loopLength_fp := int64(loopLength) << fracBits

	for t := 0; t < blockLength; t++ {
		// Same modular wrap as the linear looping path: extreme playback
		// ratios can advance by more than one loop length per output sample.
		if o.position_fp >= endLoop_fp {
			o.position_fp = startLoop_fp + (o.position_fp-startLoop_fp)%loopLength_fp
		}

		index := int32(o.position_fp >> fracBits)

		i0 := o.loopIndex(index-1, loopLength)
		i1 := o.loopIndex(index, loopLength)
		i2 := o.loopIndex(index+1, loopLength)
		i3 := o.loopIndex(index+2, loopLength)

		block[t] = o.catmullRom(
			o.data[i0], o.data[i1], o.data[i2], o.data[i3],
			o.position_fp&(fracUnit-1),
		)

		o.position_fp += pitchRatio_fp
	}

	return true
}

// loopIndex maps an index near the loop interval back into [startLoop, endLoop)
// with periodic wrapping. The four spline points can lie up to two positions
// on either side of the current index, so a single add/subtract of the loop
// length is not enough for very short loops; a modular reduction always lands
// inside the interval without ever touching samples of another instrument.
func (o *oscillator) loopIndex(index int32, loopLength int32) int32 {
	relative := index - o.startLoop
	relative %= loopLength
	if relative < 0 {
		relative += loopLength
	}
	return o.startLoop + relative
}

// catmullRom evaluates the Catmull-Rom spline through the four surrounding
// sample points at the fixed-point fraction a_fp. The fraction is in the same
// 24-bit format used by the linear path, so the playback position does not
// change between modes.
//
// If the cubic result is not finite (a defensive check; finite inputs and a
// finite fraction cannot produce one), the method falls back to the linear
// value, guaranteeing a finite, in-range output.
func (o *oscillator) catmullRom(x0, x1, x2, x3 int16, a_fp int64) float32 {
	// Work in the normalized sample domain (int16 values divided by 32768)
	// rather than the fixed-point domain: the cubic weights are order-one,
	// whereas the fixed-point formulation would multiply terms of up to
	// 2^48 and needlessly risk int64 overflow on extreme sample values.
	a := float64(a_fp) / float64(fracUnit)
	a2 := a * a
	a3 := a2 * a

	y0 := float64(x0) / 32768
	y1 := float64(x1) / 32768
	y2 := float64(x2) / 32768
	y3 := float64(x3) / 32768

	value := 0.5 * ((2 * y1) +
		(-y0+y2)*a +
		(2*y0-5*y1+4*y2-y3)*a2 +
		(-y0+3*y1-3*y2+y3)*a3)

	if math.IsNaN(value) || math.IsInf(value, 0) {
		// Defensive fallback: ordinary linear interpolation of the inner pair.
		value = y1 + a*(y2-y1)
	}

	return float32(value)
}
