package meltysynth

import "math"

func (o *oscillator) startByRegion(data []int16, region regionPair) {
	sample := region.instrument.Sample
	o.startByRegionSample(data, region, sample)
}

// startByRegionSample starts the oscillator using the given sample header
// while keeping all synthesis parameters from the region. It is used both
// for ordinary mono samples and, together with startStereoByRegion, for the
// individual channels of a linked stereo pair.
func (o *oscillator) startByRegionSample(data []int16, region regionPair, sample *SampleHeader) {
	loopMode := region.GetSampleModes()
	sampleRate := sample.SampleRate
	sampleStart := sample.Start + region.GetStartAddressOffset()
	sampleEnd := sample.End + region.GetEndAddressOffset()
	startLoop := sample.StartLoop + region.GetStartLoopAddressOffset()
	endLoop := sample.EndLoop + region.GetEndLoopAddressOffset()
	rootKey := region.GetRootKey()
	coarseTune := region.GetCoarseTune()
	fineTune := region.GetFineTune()
	scaleTuning := region.GetScaleTuning()

	o.start(data, loopMode, sampleRate, sampleStart, sampleEnd, startLoop, endLoop, rootKey, coarseTune, fineTune, scaleTuning)
}

// startStereoByRegion starts a linked stereo pair. The region's own sample
// is the left channel and its validated link partner the right channel.
// Both channels share the region's parameters so they stay synchronized.
func (o *oscillator) startStereoByRegion(data []int16, region regionPair) {
	left := region.instrument.Sample
	right := left.linkPartner

	loopMode := region.GetSampleModes()
	sampleRate := left.SampleRate
	leftStart := left.Start + region.GetStartAddressOffset()
	leftEnd := left.End + region.GetEndAddressOffset()
	leftStartLoop := left.StartLoop + region.GetStartLoopAddressOffset()
	leftEndLoop := left.EndLoop + region.GetEndLoopAddressOffset()
	rightStart := right.Start + region.GetStartAddressOffset()
	rightEnd := right.End + region.GetEndAddressOffset()
	rightStartLoop := right.StartLoop + region.GetStartLoopAddressOffset()
	rightEndLoop := right.EndLoop + region.GetEndLoopAddressOffset()
	rootKey := region.GetRootKey()
	coarseTune := region.GetCoarseTune()
	fineTune := region.GetFineTune()
	scaleTuning := region.GetScaleTuning()

	o.startStereo(data, loopMode, sampleRate,
		leftStart, leftEnd, leftStartLoop, leftEndLoop,
		rightStart, rightEnd, rightStartLoop, rightEndLoop,
		rootKey, coarseTune, fineTune, scaleTuning)
}

func (env *volumeEnvelope) startByRegion(region regionPair, key int32, velocity int32) {
	// If the release time is shorter than 10 ms, it will be clamped to 10 ms to avoid pop noise.

	delay := region.GetDelayVolumeEnvelope()
	attack := region.GetAttackVolumeEnvelope()
	hold := region.GetHoldVolumeEnvelope() * calcKeyNumberToMultiplyingFactor(region.GetKeyNumberToVolumeEnvelopeHold(), key)
	decay := region.GetDecayVolumeEnvelope() * calcKeyNumberToMultiplyingFactor(region.GetKeyNumberToVolumeEnvelopeDecay(), key)
	sustain := calcDecibelsToLinear(-region.GetSustainVolumeEnvelope())
	release := float32(math.Max(float64(region.GetReleaseVolumeEnvelope()), 0.01))

	env.start(delay, attack, hold, decay, sustain, release)
}

func (env *modulationEnvelope) startByRegion(region regionPair, key int32, velocity int32) {
	// According to the implementation of TinySoundFont, the attack time should be adjusted by the velocity.

	delay := region.GetDelayModulationEnvelope()
	attack := region.GetAttackModulationEnvelope() * (float32(145-velocity) / 144)
	hold := region.GetHoldModulationEnvelope() * calcKeyNumberToMultiplyingFactor(region.GetKeyNumberToModulationEnvelopeHold(), key)
	decay := region.GetDecayModulationEnvelope() * calcKeyNumberToMultiplyingFactor(region.GetKeyNumberToModulationEnvelopeDecay(), key)
	sustain := 1 - region.GetSustainModulationEnvelope()/100
	release := region.GetReleaseModulationEnvelope()

	env.start(delay, attack, hold, decay, sustain, release)
}

func (lfo *lfo) startVibrato(region regionPair, key int32, velocity int32) {
	lfo.start(region.GetDelayVibratoLfo(), region.GetFrequencyVibratoLfo())
}

func (lfo *lfo) startModulation(region regionPair, key int32, velocity int32) {
	lfo.start(region.GetDelayModulationLfo(), region.GetFrequencyModulationLfo())
}
