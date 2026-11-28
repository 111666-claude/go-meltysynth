package meltysynth

func arrayMultiplyAdd(a float32, x []float32, dst []float32) {
	dstLen := len(dst)
	for i := 0; i < dstLen; i++ {
		dst[i] += a * x[i]
	}
}

func arrayMultiplyAddSlope(a float32, step float32, x []float32, dst []float32) {
	dstLen := len(dst)
	for i := 0; i < dstLen; i++ {
		dst[i] += a * x[i]
		a += step
	}
}

func arrayMultiplyAddGainCurve(toneGain float32, controllerGain []float32, x []float32, dst []float32) {
	for i := 0; i < len(dst); i++ {
		dst[i] += toneGain * controllerGain[i] * x[i]
	}
}

// arrayMultiplyAddGainCurveSlope mixes x using a per-sample controller gain
// curve and a block-constant tone gain that is cross-faded from a at the
// first sample towards a+step*n at the end of the block. The cross-fade keeps
// consecutive blocks continuous without stretching the controller ramp.
func arrayMultiplyAddGainCurveSlope(a float32, step float32, controllerGain []float32, x []float32, dst []float32) {
	for i := 0; i < len(dst); i++ {
		dst[i] += controllerGain[i] * a * x[i]
		a += step
	}
}
