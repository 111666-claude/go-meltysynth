package meltysynth

// controllerSmoother performs a sample-accurate linear transition of a single
// controller value (channel volume, pan or expression) towards a target value.
//
// The smoother is advanced one block at a time by the synthesizer, and all
// state is measured in output samples, so splitting a Render call into
// smaller chunks produces exactly the same per-sample output as a single
// Render call covering the whole length.
type controllerSmoother struct {
	// The value the transition is moving towards.
	targetValue float32

	// The value applied to the most recently produced sample.
	currentValue float32

	// The per-sample increment of the transition.
	step float32

	// The number of samples still to be produced before the target is reached.
	remaining int32

	// The total length, in samples, of the transitions started by setTarget.
	// A zero length means that controller changes apply immediately.
	length int32
}

// resetValue immediately moves the smoother to the given value, cancelling
// any transition that may be in progress.
func (cs *controllerSmoother) resetValue(value float32) {
	cs.targetValue = value
	cs.currentValue = value
	cs.step = 0
	cs.remaining = 0
}

// setTarget starts a transition from the currently applied value towards the
// given target. When smoothing is disabled (length == 0), or when the target
// equals the current value, the change takes effect immediately without
// starting a transition. A new target received while a previous transition
// is still in progress restarts the ramp from the current sample value.
func (cs *controllerSmoother) setTarget(value float32) {
	if cs.length == 0 || value == cs.currentValue {
		cs.resetValue(value)
		return
	}

	cs.targetValue = value
	cs.step = (value - cs.currentValue) / float32(cs.length)
	cs.remaining = cs.length
}

// processBlock fills destination with the smoothed values of the next
// blockSize samples. Once the transition has completed, the target value is
// held for every subsequent sample.
func (cs *controllerSmoother) processBlock(destination []float32) {
	blockSize := int32(len(destination))

	if cs.remaining == 0 {
		for i := int32(0); i < blockSize; i++ {
			destination[i] = cs.targetValue
		}
		cs.currentValue = cs.targetValue
		return
	}

	if blockSize <= cs.remaining {
		// The whole block is covered by the transition. The final sample of
		// the transition is forced to the exact target value to avoid
		// accumulated floating-point drift.
		for i := int32(0); i < blockSize; i++ {
			cs.remaining--
			if cs.remaining == 0 {
				cs.currentValue = cs.targetValue
			} else {
				cs.currentValue += cs.step
			}
			destination[i] = cs.currentValue
		}
		return
	}

	// The transition ends somewhere inside this block.
	rampSamples := cs.remaining
	for i := int32(0); i < rampSamples; i++ {
		cs.remaining--
		if cs.remaining == 0 {
			cs.currentValue = cs.targetValue
		} else {
			cs.currentValue += cs.step
		}
		destination[i] = cs.currentValue
	}
	for i := rampSamples; i < blockSize; i++ {
		destination[i] = cs.targetValue
	}
}
