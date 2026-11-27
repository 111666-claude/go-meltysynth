package meltysynth

import (
	"encoding/binary"
	"errors"
	"io"
)

// Bounded SoundFont 2 modulator support.
//
// Only a deterministic subset of the SF2 modulator records (pmod/imod) is
// supported:
//
//   - source:      a linear, unipolar controller, either note-on velocity or
//                  MIDI CC 1 (the modulation wheel),
//   - destination: the initial attenuation generator (48) or the initial
//                  filter cutoff frequency generator (8),
//   - amount:      a constant amount (amount source must be "none"),
//   - transform:   the linear transform (0).
//
// Every record outside this subset is skipped while parsing, so an
// unsupported modulator can never be mistaken for a supported one.
// Modulator lists with a bad byte length are rejected outright.

// Source controller kinds that the bounded subset understands.
const (
	modSourceVelocity uint8 = 3 // General controller 3: Note-On Velocity
	modSourceCC1      uint8 = 1 // Continuous controller 1: Modulation Wheel
)

// Packed source-word field masks (SF2 spec, section 8.1.2).
const (
	modSrcIndexMask     uint16 = 0x007F
	modSrcCCFlag        uint16 = 0x0080
	modSrcDirectionMask uint16 = 0x0100
	modSrcPolarityMask  uint16 = 0x0200
	modSrcTypeMask      uint16 = 0x0C00
)

const (
	modTransformLinear        uint16 = 0
	modTransformAbsoluteValue uint16 = 2
)

// A modulator is one parsed SF2 modulator record. Records outside the
// supported subset are still represented (the positional index in the chunk
// must be preserved, because the bag table indexes this list), but with
// supported set to false so they are never applied to a voice.
type modulator struct {
	sourceKind  uint8 // one of modSource*; meaningful only when supported
	direction   bool  // false: increasing, true: decreasing
	amount      int16 // raw SF2 amount, in the target generator's unit
	destination uint16
	supported   bool
}

func readModulatorsFromChunk(r io.Reader, size int32) ([]modulator, error) {
	if size%10 != 0 {
		return nil, errors.New("the modulator list is invalid")
	}

	count := size / 10
	if count < 1 {
		return nil, errors.New("the modulator list is invalid")
	}

	// The last record is the all-zero terminator; bag indices only address
	// the data records, exactly as for the generator list.
	result := make([]modulator, count-1)

	for i := int32(0); i < count-1; i++ {
		var source uint16
		if err := binary.Read(r, binary.LittleEndian, &source); err != nil {
			return nil, err
		}

		var amount int16
		if err := binary.Read(r, binary.LittleEndian, &amount); err != nil {
			return nil, err
		}

		var destination uint16
		if err := binary.Read(r, binary.LittleEndian, &destination); err != nil {
			return nil, err
		}

		var amountSource uint16
		if err := binary.Read(r, binary.LittleEndian, &amountSource); err != nil {
			return nil, err
		}

		var transform uint16
		if err := binary.Read(r, binary.LittleEndian, &transform); err != nil {
			return nil, err
		}

		// Every record keeps its position in the list. Unsupported records
		// are marked as such and will be skipped at zone construction.
		result[i] = parseModulator(source, amount, destination, amountSource, transform)
	}

	// Consume the terminator record without inspecting its contents.
	if n, err := r.Read(make([]byte, 10)); err != nil {
		return nil, err
	} else if n != 10 {
		return nil, errors.New("failed to read the modulator list")
	}

	return result, nil
}

// parseModulator validates one raw record and converts it into the bounded
// representation. The supported field is false for every record outside the
// supported subset, including the all-zero terminator.
func parseModulator(source uint16, amount int16, destination uint16, amountSource uint16, transform uint16) modulator {
	result := modulator{
		amount:      amount,
		destination: destination,
	}

	// The all-zero record is the list terminator.
	if source == 0 && amount == 0 && destination == 0 && amountSource == 0 && transform == 0 {
		return result
	}

	// Only the linear transform is supported; absolute-value and any
	// unknown transform are rejected rather than reinterpreted.
	if transform != modTransformLinear {
		return result
	}

	// Modulated amounts (a non-"none" amount source) are not supported.
	if amountSource != 0 {
		return result
	}

	// Only linear, unipolar sources are supported.
	if source&modSrcTypeMask != 0 {
		return result
	}
	if source&modSrcPolarityMask != 0 {
		return result
	}

	isCC := source&modSrcCCFlag != 0
	index := uint8(source & modSrcIndexMask)

	var kind uint8
	if isCC {
		if index != modSourceCC1 {
			return result
		}
		kind = modSourceCC1
	} else {
		if index != modSourceVelocity {
			return result
		}
		kind = modSourceVelocity
	}

	// Only initial attenuation and initial filter cutoff are supported.
	if destination != gen_InitialAttenuation && destination != gen_InitialFilterCutoffFrequency {
		return result
	}

	result.sourceKind = kind
	result.direction = source&modSrcDirectionMask != 0
	result.supported = true
	return result
}

// sourceValue evaluates the normalized, unipolar controller value in the
// range [0, 1]. Velocity is fixed for the lifetime of a voice; the
// modulation wheel is read from the channel, so CC1 modulators respond to
// controller changes while a note is held. Only supported modulators reach
// this method.
func (mod modulator) sourceValue(velocity int32, channelInfo *channel) float32 {
	var value float32
	switch mod.sourceKind {
	case modSourceVelocity:
		value = float32(velocity) / 127.0
	case modSourceCC1:
		value = float32(channelInfo.modulation) / 16383.0
	default:
		return 0
	}

	if mod.direction {
		value = 1 - value
	}

	if value < 0 {
		return 0
	}
	if value > 1 {
		return 1
	}
	return value
}
