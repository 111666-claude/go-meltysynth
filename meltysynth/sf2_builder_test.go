package meltysynth

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"
)

// This file builds minimal, self-contained SF2 binaries in-memory so the
// modulator subset can be tested with controlled pmod/imod records. The
// builder emits the exact chunk layout the parser requires; no external
// SoundFont files are needed.

// testMod is one raw modulator record, written as 10 little-endian bytes.
type testMod struct {
	source       uint16
	amount       int16
	destination  uint16
	amountSource uint16
	transform    uint16
}

// Packed source words used by the tests (SF2 spec 8.1.2).
const (
	testSrcVelocityInc uint16 = 0x0003 // velocity, linear, unipolar, increasing
	testSrcVelocityDec uint16 = 0x0103 // velocity, linear, unipolar, decreasing
	testSrcCC1Inc      uint16 = 0x0081 // CC1, linear, unipolar, increasing
	testSrcCC1Dec      uint16 = 0x0181 // CC1, linear, unipolar, decreasing
)

func writeFourCC(b *bytes.Buffer, s string) {
	b.WriteString(s)
}

func writeU16(b *bytes.Buffer, v uint16) {
	var buf [2]byte
	binary.LittleEndian.PutUint16(buf[:], v)
	b.Write(buf[:])
}

func writeI16(b *bytes.Buffer, v int16) {
	writeU16(b, uint16(v))
}

func writeU32(b *bytes.Buffer, v uint32) {
	var buf [4]byte
	binary.LittleEndian.PutUint32(buf[:], v)
	b.Write(buf[:])
}

func writeI32(b *bytes.Buffer, v int32) {
	writeU32(b, uint32(v))
}

func writeFixedString(b *bytes.Buffer, s string, n int) {
	data := make([]byte, n)
	copy(data, s)
	b.Write(data)
}

// writeChunk wraps an even-length body with its four-cc id and size.
// The production parser positions itself by the exact declared size and
// does not skip RIFF pad bytes, so all emitted bodies must be even-length.
func writeChunk(b *bytes.Buffer, id string, body []byte) {
	if len(body)&1 == 1 {
		panic("chunk body must be even-length: " + id)
	}
	writeFourCC(b, id)
	writeU32(b, uint32(len(body)))
	b.Write(body)
}

func writeList(b *bytes.Buffer, listType string, body []byte) {
	writeFourCC(b, "LIST")
	// The size covers the list type and the body that follows it.
	writeU32(b, uint32(4+len(body)))
	writeFourCC(b, listType)
	b.Write(body)
}

func modBytes(mods []testMod) []byte {
	var b bytes.Buffer
	for _, m := range mods {
		writeU16(&b, m.source)
		writeI16(&b, m.amount)
		writeU16(&b, m.destination)
		writeU16(&b, m.amountSource)
		writeU16(&b, m.transform)
	}
	// Terminator record.
	for i := 0; i < 5; i++ {
		writeU16(&b, 0)
	}
	return b.Bytes()
}

// buildTestSF2 constructs a one-preset, one-instrument, one-sample SoundFont.
// The instrument zone carries the given igen generators and imod records;
// the preset zone carries the given pmod records (no preset generators).
func buildTestSF2(t *testing.T, igen []generator, imods, pmods []testMod) []byte {
	t.Helper()

	const sampleRate int32 = 44100
	const sampleFrames int32 = 4096

	// --- sdta: a bright 440 Hz sawtooth, root key 69, plus 46 zero samples
	// (the SF2 convention: oscillators may read beyond the declared end).
	// A sawtooth is rich in harmonics, so a low-pass filter measurably
	// changes its energy; a pure sine wave would make cutoff modulation
	// invisible in an RMS metric.
	var smpl bytes.Buffer
	period := float64(sampleRate) / 440.0
	for i := int32(0); i < sampleFrames; i++ {
		phase := math.Mod(float64(i), period) / period // 0..1
		v := int16(15000 * (2*phase - 1))
		writeI16(&smpl, v)
	}
	for i := 0; i < 46; i++ {
		writeI16(&smpl, 0)
	}
	var sdta bytes.Buffer
	writeChunk(&sdta, "smpl", smpl.Bytes())

	// --- pdta sub-chunks ---

	// phdr: one preset plus terminator (38 bytes each).
	var phdr bytes.Buffer
	writeFixedString(&phdr, "TestPreset", 20) // name
	writeU16(&phdr, 0)                        // preset number
	writeU16(&phdr, 0)                        // bank number
	writeU16(&phdr, 0)                        // first preset bag index
	writeI32(&phdr, 0)                        // library
	writeI32(&phdr, 0)                        // genre
	writeI32(&phdr, 0)                        // morphology
	writeFixedString(&phdr, "EOI", 20)        // terminator name
	writeU16(&phdr, 0)                        // terminator preset number
	writeU16(&phdr, 0)                        // terminator bank number
	writeU16(&phdr, 1)                        // terminator bag index (one data bag)
	writeI32(&phdr, 0)                        // library
	writeI32(&phdr, 0)                        // genre
	writeI32(&phdr, 0)                        // morphology

	// pbag: one data bag plus its terminator (4 bytes each). Generator and
	// modulator indices are element positions in their respective lists;
	// the terminator stores the count of data elements.
	var pbag bytes.Buffer
	writeU16(&pbag, 0)                  // generator index
	writeU16(&pbag, 0)                  // modulator index
	writeU16(&pbag, 1)                  // one preset generator (instrument id)
	writeU16(&pbag, uint16(len(pmods))) // modulator data count

	// pgen: the preset zone references instrument 0, then the terminator.
	var pgen bytes.Buffer
	writeU16(&pgen, gen_Instrument)
	writeU16(&pgen, 0)
	writeU16(&pgen, 0)
	writeU16(&pgen, 0)

	pmod := modBytes(pmods)

	// inst: one instrument plus terminator (22 bytes each).
	var inst bytes.Buffer
	writeFixedString(&inst, "TestInstrument", 20) // name
	writeU16(&inst, 0)                            // first instrument bag index
	writeFixedString(&inst, "EOI", 20)            // terminator name
	writeU16(&inst, 1)                            // terminator bag index (one data bag)

	// ibag: one data bag plus its terminator.
	var ibag bytes.Buffer
	writeU16(&ibag, 0)                  // generator index
	writeU16(&ibag, 0)                  // modulator index
	writeU16(&ibag, uint16(len(igen)))  // generator data count
	writeU16(&ibag, uint16(len(imods))) // modulator data count

	// igen: provided generators plus terminator.
	var igenb bytes.Buffer
	for _, g := range igen {
		writeU16(&igenb, g.generatorType)
		writeU16(&igenb, g.value)
	}
	writeU16(&igenb, 0)
	writeU16(&igenb, 0)

	imod := modBytes(imods)

	// shdr: one sample header plus terminator (46 bytes each).
	var shdr bytes.Buffer
	writeFixedString(&shdr, "TestSample", 20)
	writeI32(&shdr, 0)                // start
	writeI32(&shdr, sampleFrames)     // end
	writeI32(&shdr, 100)              // start loop
	writeI32(&shdr, sampleFrames-100) // end loop
	writeI32(&shdr, sampleRate)       // sample rate
	shdr.WriteByte(69)                // original pitch
	shdr.WriteByte(0)                 // pitch correction
	writeU16(&shdr, 0)                // link
	writeU16(&shdr, 1)                // sample type: mono
	writeFixedString(&shdr, "EOS", 20)
	for i := 0; i < 13; i++ { // 4*4 + 1 + 1 + 2 + 2 = 26 bytes
		writeU16(&shdr, 0)
	}

	var pdtaBody bytes.Buffer
	writeChunk(&pdtaBody, "phdr", phdr.Bytes())
	writeChunk(&pdtaBody, "pbag", pbag.Bytes())
	writeChunk(&pdtaBody, "pmod", pmod)
	writeChunk(&pdtaBody, "pgen", pgen.Bytes())
	writeChunk(&pdtaBody, "inst", inst.Bytes())
	writeChunk(&pdtaBody, "ibag", ibag.Bytes())
	writeChunk(&pdtaBody, "imod", imod)
	writeChunk(&pdtaBody, "igen", igenb.Bytes())
	writeChunk(&pdtaBody, "shdr", shdr.Bytes())

	// --- INFO ---
	var ifil bytes.Buffer
	writeU16(&ifil, 2)
	writeU16(&ifil, 1)
	var infoBody bytes.Buffer
	writeChunk(&infoBody, "ifil", ifil.Bytes())
	writeChunk(&infoBody, "isng", append([]byte("EMU8000"), 0)) // pad to even length
	writeChunk(&infoBody, "INAM", []byte("Test SoundFont"))     // 14 bytes, even

	// --- RIFF assembly ---
	var riff bytes.Buffer
	writeFourCC(&riff, "RIFF")
	var inner bytes.Buffer
	writeFourCC(&inner, "sfbk")
	writeList(&inner, "INFO", infoBody.Bytes())
	writeList(&inner, "sdta", sdta.Bytes())
	writeList(&inner, "pdta", pdtaBody.Bytes())
	writeU32(&riff, uint32(inner.Len()))
	riff.Write(inner.Bytes())

	return riff.Bytes()
}

func mustParseSF2(t *testing.T, data []byte) *SoundFont {
	t.Helper()
	sf, err := NewSoundFont(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("failed to parse test soundfont: %v", err)
	}
	return sf
}

// renderTestNote renders a fixed-length note and returns its RMS and peak.
func renderTestNote(t *testing.T, sf *SoundFont, velocity int32, cc1 int32) (rms, peak float64) {
	t.Helper()
	settings := NewSynthesizerSettings(44100)
	s, err := NewSynthesizer(sf, settings)
	if err != nil {
		t.Fatal(err)
	}
	if cc1 >= 0 {
		s.ProcessMidiMessage(0, 0xB0, 0x01, cc1)
	}
	s.NoteOn(0, 60, velocity)

	const n = 22050
	left := make([]float32, n)
	right := make([]float32, n)
	s.Render(left, right)

	var sumSq float64
	for i := range left {
		x := float64(left[i])
		sumSq += x * x
		if math.Abs(x) > peak {
			peak = math.Abs(x)
		}
	}
	return math.Sqrt(sumSq / n), peak
}
