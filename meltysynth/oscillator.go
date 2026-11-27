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

// oscillatorChannel holds the playback geometry of one sample within the
// shared wave data array. A stereo voice uses two of these so both channels
// advance with the same pitch ratio and loop state while reading their own
// sample data and positions.
type oscillatorChannel struct {
	data        []int16
	sampleStart int32
	sampleEnd   int32
	startLoop   int32
	endLoop     int32
	position_fp int64
}

type oscillator struct {
	synthesizer *Synthesizer

	// primary is the channel attached to the region's own sample.
	primary oscillatorChannel
	// partner is the other channel of a linked stereo pair; its data is
	// nil for ordinary mono samples.
	partner    oscillatorChannel
	stereo     bool
	loopMode   int32
	sampleRate int32
	rootKey    int32
	tune       float32

	pitchChangeScale float32
	sampleRateRatio  float32
	looping          bool
}

func newOscillator(s *Synthesizer) *oscillator {
	result := new(oscillator)
	result.synthesizer = s
	return result
}

func (o *oscillator) start(data []int16, loopMode int32, sampleRate int32, start int32, end int32, startLoop int32, endLoop int32, rootKey int32, coarseTune int32, fineTune int32, scaleTuning int32) {
	o.primary = oscillatorChannel{
		data:        data,
		sampleStart: start,
		sampleEnd:   end,
		startLoop:   startLoop,
		endLoop:     endLoop,
		position_fp: int64(start) << fracBits,
	}
	o.partner = oscillatorChannel{}
	o.stereo = false

	o.loopMode = loopMode
	o.sampleRate = sampleRate
	o.rootKey = rootKey

	o.tune = float32(coarseTune) + float32(0.01)*float32(fineTune)
	o.pitchChangeScale = float32(0.01) * float32(scaleTuning)
	o.sampleRateRatio = float32(sampleRate) / float32(o.synthesizer.SampleRate)

	if loopMode == loop_NoLoop {
		o.looping = false
	} else {
		o.looping = true
	}
}

// startStereo starts a linked stereo pair. Both channels share every
// playback parameter (pitch, loop mode, tuning) and only differ in their
// sample data and geometry, so attack, looping, release and pitch stay
// sample-synchronized.
func (o *oscillator) startStereo(data []int16, loopMode int32, sampleRate int32, leftStart, leftEnd, leftStartLoop, leftEndLoop int32, rightStart, rightEnd, rightStartLoop, rightEndLoop int32, rootKey int32, coarseTune int32, fineTune int32, scaleTuning int32) {
	o.primary = oscillatorChannel{
		data:        data,
		sampleStart: leftStart,
		sampleEnd:   leftEnd,
		startLoop:   leftStartLoop,
		endLoop:     leftEndLoop,
		position_fp: int64(leftStart) << fracBits,
	}
	o.partner = oscillatorChannel{
		data:        data,
		sampleStart: rightStart,
		sampleEnd:   rightEnd,
		startLoop:   rightStartLoop,
		endLoop:     rightEndLoop,
		position_fp: int64(rightStart) << fracBits,
	}
	o.stereo = true

	o.loopMode = loopMode
	o.sampleRate = sampleRate
	o.rootKey = rootKey

	o.tune = float32(coarseTune) + float32(0.01)*float32(fineTune)
	o.pitchChangeScale = float32(0.01) * float32(scaleTuning)
	o.sampleRateRatio = float32(sampleRate) / float32(o.synthesizer.SampleRate)

	if loopMode == loop_NoLoop {
		o.looping = false
	} else {
		o.looping = true
	}
}

func (o *oscillator) release() {
	if o.loopMode == loop_LoopUntilNoteOff {
		o.looping = false
	}
}

func (o *oscillator) process(block []float32, pitch float32) bool {
	pitchChange := o.pitchChangeScale*(pitch-float32(o.rootKey)) + o.tune
	pitchRatio := float64(o.sampleRateRatio) * math.Pow(float64(2), float64(pitchChange)/float64(12))
	return o.fillBlock(&o.primary, block, pitchRatio)
}

// processStereo renders the two channels of a linked stereo pair. The same
// pitch ratio is applied to both, and the voice ends only when both channels
// have consumed their sample data.
func (o *oscillator) processStereo(leftBlock []float32, rightBlock []float32, pitch float32) bool {
	pitchChange := o.pitchChangeScale*(pitch-float32(o.rootKey)) + o.tune
	pitchRatio := float64(o.sampleRateRatio) * math.Pow(float64(2), float64(pitchChange)/float64(12))

	leftAlive := o.fillBlock(&o.primary, leftBlock, pitchRatio)
	rightAlive := o.fillBlock(&o.partner, rightBlock, pitchRatio)
	// A channel that has reached its end must not leave stale samples in
	// the block while the other channel is still playing.
	if !leftAlive {
		for i := range leftBlock {
			leftBlock[i] = 0
		}
	}
	if !rightAlive {
		for i := range rightBlock {
			rightBlock[i] = 0
		}
	}
	return leftAlive || rightAlive
}

func (o *oscillator) fillBlock(ch *oscillatorChannel, block []float32, pitchRatio float64) bool {
	pitchRatio_fp := int64(float64(fracUnit) * pitchRatio)

	if o.looping {
		return o.fillBlock_Continuous(ch, block, pitchRatio_fp)
	} else {
		return o.fillBlock_NoLoop(ch, block, pitchRatio_fp)
	}
}

func (o *oscillator) fillBlock_NoLoop(ch *oscillatorChannel, block []float32, pitchRatio_fp int64) bool {
	blockLength := len(block)

	for t := 0; t < blockLength; t++ {
		index := int32(ch.position_fp >> fracBits)
		if index >= ch.sampleEnd {
			if t > 0 {
				for i := t; i < blockLength; i++ {
					block[i] = 0
				}
				return true
			}
			return false
		}

		x1 := int64(ch.data[index])
		x2 := int64(ch.data[index+1])
		a_fp := ch.position_fp & (fracUnit - 1)
		block[t] = fpToSample * float32((x1<<fracBits)+a_fp*(x2-x1))

		ch.position_fp += pitchRatio_fp
	}

	return true
}

func (o *oscillator) fillBlock_Continuous(ch *oscillatorChannel, block []float32, pitchRatio_fp int64) bool {
	blockLength := len(block)

	endLoop_fp := int64(ch.endLoop) << fracBits

	loopLength := int32(ch.endLoop - ch.startLoop)
	loopLength_fp := int64(loopLength) << fracBits

	for t := 0; t < blockLength; t++ {
		if ch.position_fp >= endLoop_fp {
			ch.position_fp -= loopLength_fp
		}

		index1 := int32(ch.position_fp >> fracBits)
		index2 := index1 + 1

		if index2 >= ch.endLoop {
			index2 -= loopLength
		}

		x1 := int64(ch.data[index1])
		x2 := int64(ch.data[index2])
		a_fp := ch.position_fp & (fracUnit - 1)
		block[t] = fpToSample * float32((x1<<fracBits)+a_fp*(x2-x1))

		ch.position_fp += pitchRatio_fp
	}

	return true
}
