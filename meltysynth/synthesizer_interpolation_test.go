package meltysynth

import (
	"math"
	"testing"
)

// renderWithMode drives a short chord through a full synthesizer configured
// with the given interpolation mode and returns the rendered stereo buffers.
func renderWithMode(t *testing.T, soundFont *SoundFont, mode int32) (left, right []float32) {
	t.Helper()

	settings := NewSynthesizerSettings(44100)
	settings.InterpolationMode = mode
	synthesizer, err := NewSynthesizer(soundFont, settings)
	if err != nil {
		t.Fatalf("NewSynthesizer failed: %v", err)
	}

	synthesizer.NoteOn(0, 60, 100)
	synthesizer.NoteOn(0, 64, 100)
	synthesizer.NoteOn(0, 67, 100)

	length := settings.SampleRate // 1 second of audio.
	left = make([]float32, length)
	right = make([]float32, length)
	synthesizer.Render(left, right)

	return left, right
}

func assertFinite(t *testing.T, name string, buf []float32) {
	t.Helper()
	for i, v := range buf {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			t.Fatalf("%s contains a non-finite sample at index %d", name, i)
		}
	}
}

// TestSynthesizer_InterpolationModes_Render exercises both interpolation
// modes through the complete rendering pipeline on a real SoundFont.
func TestSynthesizer_InterpolationModes_Render(t *testing.T) {
	soundFont := loadGM(t)

	linearLeft, linearRight := renderWithMode(t, soundFont, InterpolationLinear)
	cubicLeft, cubicRight := renderWithMode(t, soundFont, InterpolationCatmullRom)

	if len(linearLeft) != len(cubicLeft) || len(linearRight) != len(cubicRight) {
		t.Fatal("the output length must be identical between modes")
	}

	assertFinite(t, "linear left", linearLeft)
	assertFinite(t, "linear right", linearRight)
	assertFinite(t, "cubic left", cubicLeft)
	assertFinite(t, "cubic right", cubicRight)

	// Both renders must contain actual signal rather than silence.
	var linearEnergy, cubicEnergy float64
	for i := range linearLeft {
		linearEnergy += float64(linearLeft[i]) * float64(linearLeft[i])
		cubicEnergy += float64(cubicLeft[i]) * float64(cubicLeft[i])
	}
	if linearEnergy == 0 || cubicEnergy == 0 {
		t.Fatal("rendered output must not be silent")
	}

	// The two modes must not produce bit-identical output: the cubic spline
	// changes interpolation values at fractional playback positions.
	identical := true
	for i := range linearLeft {
		if linearLeft[i] != cubicLeft[i] || linearRight[i] != cubicRight[i] {
			identical = false
			break
		}
	}
	if identical {
		t.Fatal("Catmull-Rom rendering must differ from linear rendering")
	}
}

// TestSynthesizer_DefaultInterpolationIsLinear ensures existing users keep
// the original linear behavior without touching the new setting.
func TestSynthesizer_DefaultInterpolationIsLinear(t *testing.T) {
	soundFont := loadGM(t)

	settings := NewSynthesizerSettings(44100)
	if settings.InterpolationMode != InterpolationLinear {
		t.Fatal("NewSynthesizerSettings must default to linear interpolation")
	}

	synthesizer, err := NewSynthesizer(soundFont, settings)
	if err != nil {
		t.Fatalf("NewSynthesizer failed: %v", err)
	}
	if synthesizer.InterpolationMode != InterpolationLinear {
		t.Fatal("the synthesizer must default to linear interpolation")
	}
}

// TestSynthesizer_InvalidInterpolationMode checks settings validation.
func TestSynthesizer_InvalidInterpolationMode(t *testing.T) {
	soundFont := loadGM(t)

	settings := NewSynthesizerSettings(44100)
	settings.InterpolationMode = 42
	if _, err := NewSynthesizer(soundFont, settings); err == nil {
		t.Fatal("an invalid interpolation mode must be rejected")
	}
}
