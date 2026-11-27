package meltysynth

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"
)

// This file builds minimal, self-contained SF2 binaries in-memory so linked
// stereo sample pairs can be tested with controlled sample headers and
// wave data. No external SoundFont files are needed.

func sf2WriteFourCC(b *bytes.Buffer, s string) {
	b.WriteString(s)
}

func sf2WriteU16(b *bytes.Buffer, v uint16) {
	var buf [2]byte
	binary.LittleEndian.PutUint16(buf[:], v)
	b.Write(buf[:])
}

func sf2WriteI16(b *bytes.Buffer, v int16) {
	sf2WriteU16(b, uint16(v))
}

func sf2WriteU32(b *bytes.Buffer, v uint32) {
	var buf [4]byte
	binary.LittleEndian.PutUint32(buf[:], v)
	b.Write(buf[:])
}

func sf2WriteI32(b *bytes.Buffer, v int32) {
	sf2WriteU32(b, uint32(v))
}

func sf2WriteFixedString(b *bytes.Buffer, s string, n int) {
	data := make([]byte, n)
	copy(data, s)
	b.Write(data)
}

// sf2WriteChunk wraps an even-length body with its four-cc id and size.
// The production parser positions itself by the exact declared size and
// does not skip RIFF pad bytes, so all emitted bodies must be even-length.
func sf2WriteChunk(b *bytes.Buffer, id string, body []byte) {
	if len(body)&1 == 1 {
		panic("chunk body must be even-length: " + id)
	}
	sf2WriteFourCC(b, id)
	sf2WriteU32(b, uint32(len(body)))
	b.Write(body)
}

func sf2WriteList(b *bytes.Buffer, listType string, body []byte) {
	sf2WriteFourCC(b, "LIST")
	sf2WriteU32(b, uint32(4+len(body)))
	sf2WriteFourCC(b, listType)
	b.Write(body)
}

// sf2SampleSpec describes one sample header together with its wave data.
type sf2SampleSpec struct {
	name       string
	data       []int16
	startLoop  int32 // relative to the sample's own start
	endLoop    int32 // relative to the sample's own start; zero span = no loop
	sampleRate int32
	rootKey    uint8
	link       uint16
	sampleType uint16
	// overrides replace the computed absolute data span; used by the
	// out-of-range fixtures.
	startOverride int32
	endOverride   int32
}

// sf2RegionSpec binds an instrument zone to a sample and optionally adds
// extra generators (e.g. sample modes).
type sf2RegionSpec struct {
	sampleIndex int
	gens        []generator
}

// buildStereoTestSF2 constructs a one-preset, one-instrument SoundFont with
// arbitrary samples and instrument regions. Each sample's wave data is laid
// out back-to-back in the smpl chunk, followed by 46 zero guard samples as
// required by the SF2 convention.
func buildStereoTestSF2(t *testing.T, samples []sf2SampleSpec, regions []sf2RegionSpec) []byte {
	t.Helper()

	// --- sdta: concatenate every sample's wave data. ---
	var smpl bytes.Buffer
	type placement struct{ start, end int32 }
	placements := make([]placement, len(samples))
	for i, spec := range samples {
		start := int32(smpl.Len() / 2)
		for _, v := range spec.data {
			sf2WriteI16(&smpl, v)
		}
		end := int32(smpl.Len() / 2)
		placements[i] = placement{start: start, end: end}
	}
	for i := 0; i < 46; i++ {
		sf2WriteI16(&smpl, 0)
	}
	var sdta bytes.Buffer
	sf2WriteChunk(&sdta, "smpl", smpl.Bytes())

	// --- shdr: one record per sample plus the EOS terminator (46 bytes). ---
	var shdr bytes.Buffer
	for i, spec := range samples {
		pl := placements[i]
		start, end := pl.start, pl.end
		if spec.startOverride != 0 || spec.endOverride != 0 {
			start, end = spec.startOverride, spec.endOverride
		}
		var startLoop, endLoop int32
		if spec.endLoop > spec.startLoop {
			startLoop = start + spec.startLoop
			endLoop = start + spec.endLoop
		}
		sf2WriteFixedString(&shdr, spec.name, 20)
		sf2WriteI32(&shdr, start)
		sf2WriteI32(&shdr, end)
		sf2WriteI32(&shdr, startLoop)
		sf2WriteI32(&shdr, endLoop)
		sf2WriteI32(&shdr, spec.sampleRate)
		shdr.WriteByte(spec.rootKey)
		shdr.WriteByte(0) // pitch correction
		sf2WriteU16(&shdr, spec.link)
		sf2WriteU16(&shdr, spec.sampleType)
	}
	sf2WriteFixedString(&shdr, "EOS", 20)
	for i := 0; i < 13; i++ { // 26 zero bytes
		sf2WriteU16(&shdr, 0)
	}

	// --- inst: one instrument plus terminator (22 bytes). ---
	var inst bytes.Buffer
	sf2WriteFixedString(&inst, "TestInstrument", 20)
	sf2WriteU16(&inst, 0)
	sf2WriteFixedString(&inst, "EOI", 20)
	sf2WriteU16(&inst, uint16(len(regions)))

	// --- ibag: one bag per region plus terminator (4 bytes). ---
	var ibag bytes.Buffer
	var igen bytes.Buffer
	for _, region := range regions {
		sf2WriteU16(&ibag, uint16(igen.Len()/4)) // generator index
		sf2WriteU16(&ibag, 0)                    // modulator index
		for _, g := range region.gens {
			sf2WriteU16(&igen, g.generatorType)
			sf2WriteU16(&igen, g.value)
		}
		sf2WriteU16(&igen, gen_SampleID)
		sf2WriteU16(&igen, uint16(region.sampleIndex))
	}
	// Bag terminator: generator and modulator data counts.
	sf2WriteU16(&ibag, uint16(igen.Len()/4))
	sf2WriteU16(&ibag, 0)
	// Generator terminator.
	sf2WriteU16(&igen, 0)
	sf2WriteU16(&igen, 0)

	// Empty imod: just the 10-byte terminator record.
	var imod bytes.Buffer
	for i := 0; i < 5; i++ {
		sf2WriteU16(&imod, 0)
	}

	// --- phdr: one preset plus terminator (38 bytes). ---
	var phdr bytes.Buffer
	sf2WriteFixedString(&phdr, "TestPreset", 20)
	sf2WriteU16(&phdr, 0) // preset number
	sf2WriteU16(&phdr, 0) // bank number
	sf2WriteU16(&phdr, 0) // first preset bag index
	sf2WriteI32(&phdr, 0)
	sf2WriteI32(&phdr, 0)
	sf2WriteI32(&phdr, 0)
	sf2WriteFixedString(&phdr, "EOI", 20)
	sf2WriteU16(&phdr, 0)
	sf2WriteU16(&phdr, 0)
	sf2WriteU16(&phdr, 1) // one data bag
	sf2WriteI32(&phdr, 0)
	sf2WriteI32(&phdr, 0)
	sf2WriteI32(&phdr, 0)

	// --- pbag / pgen / pmod: one preset zone referencing instrument 0. ---
	var pbag bytes.Buffer
	sf2WriteU16(&pbag, 0)
	sf2WriteU16(&pbag, 0)
	sf2WriteU16(&pbag, 1)
	sf2WriteU16(&pbag, 0)

	var pgen bytes.Buffer
	sf2WriteU16(&pgen, gen_Instrument)
	sf2WriteU16(&pgen, 0)
	sf2WriteU16(&pgen, 0)
	sf2WriteU16(&pgen, 0)

	var pmod bytes.Buffer
	for i := 0; i < 5; i++ {
		sf2WriteU16(&pmod, 0)
	}

	var pdtaBody bytes.Buffer
	sf2WriteChunk(&pdtaBody, "phdr", phdr.Bytes())
	sf2WriteChunk(&pdtaBody, "pbag", pbag.Bytes())
	sf2WriteChunk(&pdtaBody, "pmod", pmod.Bytes())
	sf2WriteChunk(&pdtaBody, "pgen", pgen.Bytes())
	sf2WriteChunk(&pdtaBody, "inst", inst.Bytes())
	sf2WriteChunk(&pdtaBody, "ibag", ibag.Bytes())
	sf2WriteChunk(&pdtaBody, "imod", imod.Bytes())
	sf2WriteChunk(&pdtaBody, "igen", igen.Bytes())
	sf2WriteChunk(&pdtaBody, "shdr", shdr.Bytes())

	// --- INFO ---
	var ifil bytes.Buffer
	sf2WriteU16(&ifil, 2)
	sf2WriteU16(&ifil, 1)
	var infoBody bytes.Buffer
	sf2WriteChunk(&infoBody, "ifil", ifil.Bytes())
	sf2WriteChunk(&infoBody, "isng", append([]byte("EMU8000"), 0))
	sf2WriteChunk(&infoBody, "INAM", []byte("Test SoundFont"))

	// --- RIFF assembly ---
	var inner bytes.Buffer
	sf2WriteFourCC(&inner, "sfbk")
	sf2WriteList(&inner, "INFO", infoBody.Bytes())
	sf2WriteList(&inner, "sdta", sdta.Bytes())
	sf2WriteList(&inner, "pdta", pdtaBody.Bytes())

	var riff bytes.Buffer
	sf2WriteFourCC(&riff, "RIFF")
	sf2WriteU32(&riff, uint32(inner.Len()))
	riff.Write(inner.Bytes())

	return riff.Bytes()
}

// makeSineFrames returns n frames of a sine wave at the given frequency.
func makeSineFrames(n int32, sampleRate int32, freq float64, amplitude float64) []int16 {
	out := make([]int16, n)
	for i := int32(0); i < n; i++ {
		v := amplitude * math.Sin(2*math.Pi*freq*float64(i)/float64(sampleRate))
		out[i] = int16(v)
	}
	return out
}

func sf2MustParse(t *testing.T, data []byte) *SoundFont {
	t.Helper()
	sf, err := NewSoundFont(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("failed to parse test soundfont: %v", err)
	}
	return sf
}

// renderStereoNote renders a fixed-length note with effects disabled so
// the measured energy reflects the raw channel placement only.
func renderStereoNote(t *testing.T, sf *SoundFont, key int32) (left, right []float32) {
	t.Helper()
	settings := NewSynthesizerSettings(44100)
	settings.EnableReverbAndChorus = false
	s, err := NewSynthesizer(sf, settings)
	if err != nil {
		t.Fatal(err)
	}
	s.NoteOn(0, key, 100)

	const n = 22050
	left = make([]float32, n)
	right = make([]float32, n)
	s.Render(left, right)
	return left, right
}

func rmsEnergy(x []float32) float64 {
	var sumSq float64
	for _, v := range x {
		sumSq += float64(v) * float64(v)
	}
	return math.Sqrt(sumSq / float64(len(x)))
}
