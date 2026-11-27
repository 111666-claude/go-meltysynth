package meltysynth

import "errors"

const (
	synth_DefaultBlockSize                 int32   = 64
	synth_DefaultMaximumPolyphony          int32   = 64
	synth_DefaultEnableReverbAndChorus     bool    = true
	synth_DefaultEnableSmoothVoiceStealing bool    = false
	synth_DefaultVoiceStealingFadeSeconds  float32 = 0.005
)

type SynthesizerSettings struct {
	SampleRate            int32
	BlockSize             int32
	MaximumPolyphony      int32
	EnableReverbAndChorus bool

	// EnableSmoothVoiceStealing makes voice stealing crossfade instead of
	// cutting the stolen voice off instantly. When a new note reuses a voice
	// that is still sounding, the old voice keeps rendering for a short
	// fade-out and the new voice ramps in over the same interval, so no
	// waveform discontinuity occurs at the stealing point.
	// When disabled (the default), the output is identical to the previous
	// behavior.
	EnableSmoothVoiceStealing bool

	// VoiceStealingFadeSeconds is the length of the crossfade applied when a
	// voice is stolen in the smooth voice stealing mode.
	// While a fade-out is in progress, the stolen voice occupies one of the
	// extra tail voices; the number of extra tail voices is bounded by
	// MaximumPolyphony, so the total number of voice objects never exceeds
	// twice MaximumPolyphony regardless of the incoming event rate.
	VoiceStealingFadeSeconds float32
}

func NewSynthesizerSettings(sampleRate int32) *SynthesizerSettings {
	result := new(SynthesizerSettings)

	result.SampleRate = sampleRate
	result.BlockSize = synth_DefaultBlockSize
	result.MaximumPolyphony = synth_DefaultMaximumPolyphony
	result.EnableReverbAndChorus = synth_DefaultEnableReverbAndChorus
	result.EnableSmoothVoiceStealing = synth_DefaultEnableSmoothVoiceStealing
	result.VoiceStealingFadeSeconds = synth_DefaultVoiceStealingFadeSeconds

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

	if settings.EnableSmoothVoiceStealing {
		if !(0 < settings.VoiceStealingFadeSeconds && settings.VoiceStealingFadeSeconds <= 1) {
			return errors.New("the voice stealing fade length must be greater than 0 and at most 1 second")
		}
	}

	return nil
}
