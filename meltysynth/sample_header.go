package meltysynth

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// SF2 sample types (the lower 15 bits of dwSampleType).
// A ROM sample additionally has the highest bit set.
const (
	sampleType_Mono         uint16 = 1
	sampleType_Right        uint16 = 2
	sampleType_Left         uint16 = 4
	sampleType_RomFlag      uint16 = 0x8000
	sampleType_LocationMask uint16 = 0x7FFF
)

type SampleHeader struct {
	Name            string
	Start           int32
	End             int32
	StartLoop       int32
	EndLoop         int32
	SampleRate      int32
	OriginalPitch   uint8
	PitchCorrection int8
	Link            uint16
	SampleType      uint16

	// linkPartner points to the other channel of a validated linked
	// (stereo) sample pair, and is nil for mono samples or broken links.
	// The validation in resolveSampleLinks only sets it when both headers
	// form a reciprocal left/right pair with compatible parameters.
	linkPartner *SampleHeader
}

func readSampleHeadersFromChunk(r io.Reader, size int32) ([]*SampleHeader, error) {
	var n int
	var err error

	if size%46 != 0 {
		return nil, errors.New("the sample header list is invalid")
	}

	count := size/46 - 1
	headers := make([]*SampleHeader, count)

	for i := int32(0); i < count; i++ {
		header := new(SampleHeader)

		header.Name, err = readFixedLengthString(r, 20)
		if err != nil {
			return nil, err
		}

		var start int32
		err = binary.Read(r, binary.LittleEndian, &start)
		if err != nil {
			return nil, err
		}
		header.Start = start

		var end int32
		err = binary.Read(r, binary.LittleEndian, &end)
		if err != nil {
			return nil, err
		}
		header.End = end

		var startLoop int32
		err = binary.Read(r, binary.LittleEndian, &startLoop)
		if err != nil {
			return nil, err
		}
		header.StartLoop = startLoop

		var endLoop int32
		err = binary.Read(r, binary.LittleEndian, &endLoop)
		if err != nil {
			return nil, err
		}
		header.EndLoop = endLoop

		var sampleRate int32
		err = binary.Read(r, binary.LittleEndian, &sampleRate)
		if err != nil {
			return nil, err
		}
		header.SampleRate = sampleRate

		var originalPitch uint8
		err = binary.Read(r, binary.LittleEndian, &originalPitch)
		if err != nil {
			return nil, err
		}
		header.OriginalPitch = originalPitch

		var pitchCorrection int8
		err = binary.Read(r, binary.LittleEndian, &pitchCorrection)
		if err != nil {
			return nil, err
		}
		header.PitchCorrection = pitchCorrection

		var link uint16
		err = binary.Read(r, binary.LittleEndian, &link)
		if err != nil {
			return nil, err
		}
		header.Link = link

		var sampleType uint16
		err = binary.Read(r, binary.LittleEndian, &sampleType)
		if err != nil {
			return nil, err
		}
		header.SampleType = sampleType

		headers[i] = header
	}

	// The last one is the terminator.
	n, err = r.Read(make([]byte, 46))
	if err != nil {
		return nil, err
	}
	if n != 46 {
		return nil, errors.New("failed to read the sample header list")
	}

	return headers, nil
}

// isLinked reports whether the header belongs to a stereo sample pair
// (a left or right channel sample).
func (header *SampleHeader) isLinked() bool {
	location := header.SampleType & sampleType_LocationMask
	return location == sampleType_Left || location == sampleType_Right
}

// isLeftChannel reports whether the header is the left channel of a
// validated stereo pair.
func (header *SampleHeader) isLeftChannel() bool {
	return header.SampleType&sampleType_LocationMask == sampleType_Left && header.linkPartner != nil
}

// validateAndLinkSamples checks every sample header against the SF2
// specification and, for linked samples, builds the reciprocal left/right
// pairing. A broken link, an inconsistent pair, conflicting playback
// parameters, a ROM sample or out-of-range sample/loop data is reported as
// an error instead of being silently played as mono silence.
func validateAndLinkSamples(headers []*SampleHeader, waveLength int) error {
	for i, header := range headers {
		if header.SampleType&sampleType_RomFlag != 0 {
			return fmt.Errorf("the sample %q (index %d) is a ROM sample, which is not supported", header.Name, i)
		}

		location := header.SampleType & sampleType_LocationMask
		switch location {
		case sampleType_Mono, sampleType_Right, sampleType_Left:
		default:
			return fmt.Errorf("the sample %q (index %d) has an unknown sample type %d", header.Name, i, header.SampleType)
		}

		// The oscillator interpolates one frame past the declared end,
		// so the full playable range must stay inside the wave data.
		if !(0 <= header.Start && header.Start < header.End && int(header.End)+1 <= waveLength) {
			return fmt.Errorf("the sample %q (index %d) has an out-of-range data span [%d, %d)", header.Name, i, header.Start, header.End)
		}

		// A zero loop span marks a non-looping sample; any non-zero span
		// must describe a valid loop inside the sample data.
		if header.StartLoop != 0 || header.EndLoop != 0 {
			if !(header.Start <= header.StartLoop && header.StartLoop < header.EndLoop && header.EndLoop <= header.End) {
				return fmt.Errorf("the sample %q (index %d) has an out-of-range loop span [%d, %d)", header.Name, i, header.StartLoop, header.EndLoop)
			}
		}

		if !(0 < header.SampleRate) {
			return fmt.Errorf("the sample %q (index %d) has an invalid sample rate %d", header.Name, i, header.SampleRate)
		}

		if location == sampleType_Mono && header.Link != 0 {
			return fmt.Errorf("the mono sample %q (index %d) must not carry a sample link %d", header.Name, i, header.Link)
		}
	}

	for i, header := range headers {
		if !header.isLinked() {
			continue
		}

		if !(0 <= int(header.Link) && int(header.Link) < len(headers)) {
			return fmt.Errorf("the linked sample %q (index %d) points to an out-of-range sample index %d", header.Name, i, header.Link)
		}

		partner := headers[header.Link]

		// The link must be reciprocal: the partner has to point back.
		if partner.Link != uint16(i) {
			return fmt.Errorf("the linked sample %q (index %d) and sample %q (index %d) do not link each other", header.Name, i, partner.Name, header.Link)
		}

		location := header.SampleType & sampleType_LocationMask
		partnerLocation := partner.SampleType & sampleType_LocationMask
		if location == partnerLocation ||
			(location == sampleType_Left && partnerLocation != sampleType_Right) ||
			(location == sampleType_Right && partnerLocation != sampleType_Left) {
			return fmt.Errorf("the linked samples %q (index %d) and %q (index %d) do not form a left/right pair", header.Name, i, partner.Name, header.Link)
		}

		// The two channels must stay sample-accurate, so their playback
		// geometry and pitch have to match.
		if partner.SampleRate != header.SampleRate {
			return fmt.Errorf("the stereo pair %q (index %d) and %q (index %d) has conflicting sample rates %d and %d", header.Name, i, partner.Name, header.Link, header.SampleRate, partner.SampleRate)
		}
		if partner.End-partner.Start != header.End-header.Start {
			return fmt.Errorf("the stereo pair %q (index %d) and %q (index %d) has conflicting sample lengths", header.Name, i, partner.Name, header.Link)
		}
		if partner.EndLoop-partner.StartLoop != header.EndLoop-header.StartLoop {
			return fmt.Errorf("the stereo pair %q (index %d) and %q (index %d) has conflicting loop lengths", header.Name, i, partner.Name, header.Link)
		}
		if partner.OriginalPitch != header.OriginalPitch {
			return fmt.Errorf("the stereo pair %q (index %d) and %q (index %d) has conflicting root keys", header.Name, i, partner.Name, header.Link)
		}

		header.linkPartner = partner
	}

	return nil
}
