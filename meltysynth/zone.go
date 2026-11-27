package meltysynth

import (
	"errors"
)

type zone struct {
	generators []generator
	modulators []modulator
}

func createZones(infos []*zoneInfo, generators []generator, modulators []modulator) ([]*zone, error) {
	if len(infos) <= 1 {
		return nil, errors.New("no valid zone was found")
	}

	// The last one is the terminator.
	count := len(infos) - 1
	zones := make([]*zone, count)

	for i := 0; i < count; i++ {
		info := infos[i]

		zo := new(zone)
		zo.generators = make([]generator, info.generatorCount)
		for j := int32(0); j < info.generatorCount; j++ {
			index := info.generatorIndex + j
			if index < 0 || int(index) >= len(generators) {
				return nil, errors.New("the generator index in the zone list is out of range")
			}
			zo.generators[j] = generators[index]
		}

		// The list is positional (the bag table indexes it), so unsupported
		// records keep their slot while parsing; only supported ones are
		// copied into the zone.
		zo.modulators = make([]modulator, 0, info.modulatorCount)
		for j := int32(0); j < info.modulatorCount; j++ {
			index := info.modulatorIndex + j
			if index < 0 || int(index) >= len(modulators) {
				return nil, errors.New("the modulator index in the zone list is out of range")
			}
			if mod := modulators[index]; mod.supported {
				zo.modulators = append(zo.modulators, mod)
			}
		}

		zones[i] = zo
	}

	return zones, nil
}

func createEmptyZone() *zone {
	result := new(zone)
	result.generators = make([]generator, 0)
	result.modulators = make([]modulator, 0)
	return result
}
