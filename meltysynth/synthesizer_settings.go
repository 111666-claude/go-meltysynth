package meltysynth

import "errors"

const (
	synth_DefaultBlockSize             int32 = 64
	synth_DefaultMaximumPolyphony      int32 = 64
	synth_DefaultEnableReverbAndChorus bool  = true
)

// Interpolation modes used by the oscillator.
const (
	// InterpolationLinear performs first-order linear interpolation between
	// two adjacent sample points. It is the default mode and reproduces the
	// original rendering sample-for-sample.
	InterpolationLinear int32 = 0

	// InterpolationCatmullRom performs Catmull-Rom cubic interpolation using
	// the four sample points around the playback position. It preserves more
	// of the waveform detail when low sample rate instruments are played at
	// high pitches, at the cost of slight overshoot (up to about 12.5%) at
	// sharp transients.
	InterpolationCatmullRom int32 = 1
)

type SynthesizerSettings struct {
	SampleRate            int32
	BlockSize             int32
	MaximumPolyphony      int32
	EnableReverbAndChorus bool
	InterpolationMode     int32
}

func NewSynthesizerSettings(sampleRate int32) *SynthesizerSettings {
	result := new(SynthesizerSettings)

	result.SampleRate = sampleRate
	result.BlockSize = synth_DefaultBlockSize
	result.MaximumPolyphony = synth_DefaultMaximumPolyphony
	result.EnableReverbAndChorus = synth_DefaultEnableReverbAndChorus
	result.InterpolationMode = InterpolationLinear

	return result
}

func (settings *SynthesizerSettings) validate() error {
	if !(16000 <= settings.SampleRate && settings.SampleRate <= 192000) {
		return errors.New("the sample rate must be between 16000 and 192000")
	}

	if !(8 <= settings.BlockSize && settings.BlockSize <= 1024) {
		return errors.New("the block size must be between 8 and 1024")
	}

	if !(8 <= settings.MaximumPolyphony && settings.MaximumPolyphony <= 256) {
		return errors.New("the maximum number of polyphony must be between 8 and 256")
	}

	switch settings.InterpolationMode {
	case InterpolationLinear, InterpolationCatmullRom:
	default:
		return errors.New("the interpolation mode must be InterpolationLinear or InterpolationCatmullRom")
	}

	return nil
}
