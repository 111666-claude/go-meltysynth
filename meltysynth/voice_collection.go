package meltysynth

import "math"

type voiceCollection struct {
	synthesizer      *Synthesizer
	voices           []*voice
	activeVoiceCount int32

	// Smooth voice stealing (enabled only when the synthesizer's
	// EnableSmoothVoiceStealing is set).
	//
	// A stolen voice is not reused immediately; it is moved to the fading
	// list, where it keeps rendering a short fade-out tail. The new note is
	// assigned a different voice object taken from the inactive stack.
	//
	// The number of extra tail voices is bounded by the capacity of the
	// fading list (the same as the maximum polyphony). When the list is
	// full, the oldest tail is dropped, so the total number of voice objects
	// never grows regardless of how frequently voices are stolen.
	fading         []*voice
	fadeVoiceCount int32
	inactive       []*voice
}

func newVoiceCollection(s *Synthesizer, maxActiveVoiceCount int32) *voiceCollection {
	result := &voiceCollection{
		synthesizer: s,
		voices:      make([]*voice, maxActiveVoiceCount),
	}
	for i := 0; i < len(result.voices); i++ {
		result.voices[i] = newVoice(s)
	}
	result.activeVoiceCount = 0

	if s.EnableSmoothVoiceStealing {
		capacity := maxActiveVoiceCount
		result.fading = make([]*voice, capacity)
		result.inactive = make([]*voice, 0, capacity)
		for i := int32(0); i < capacity; i++ {
			result.inactive = append(result.inactive, newVoice(s))
		}
	}

	return result
}

func (vc *voiceCollection) requestNew(region *InstrumentRegion, channel int32) *voice {
	exclusiveClass := region.GetExclusiveClass()

	if vc.fading != nil {
		return vc.requestNewSmooth(region, channel, exclusiveClass)
	}

	// If an exclusive class is assigned to the region, find a voice with the same class.
	// If found, reuse it to avoid playing multiple voices with the same class at a time.
	if exclusiveClass != 0 {
		for i := int32(0); i < vc.activeVoiceCount; i++ {
			voice := vc.voices[i]
			if voice.exclusiveClass == exclusiveClass && voice.channel == channel {
				return voice
			}
		}
	}

	// If the number of active voices is less than the limit, use a free one.
	if int(vc.activeVoiceCount) < len(vc.voices) {
		free := vc.voices[vc.activeVoiceCount]
		vc.activeVoiceCount++
		return free
	}

	// Too many active voices...
	// Find one which has the lowest priority.
	var candidate *voice = nil
	var lowestPriority float32 = math.MaxFloat32
	for i := int32(0); i < vc.activeVoiceCount; i++ {
		voice := vc.voices[i]
		priority := voice.getPriority()
		if priority < lowestPriority {
			lowestPriority = priority
			candidate = voice
		} else if priority == lowestPriority {
			// Same priority...
			// The older one should be more suitable for reuse.
			if voice.voiceLength > candidate.voiceLength {
				candidate = voice
			}
		}
	}
	return candidate
}

// requestNewSmooth selects a voice to be replaced using the same rules as the
// default mode, but instead of reusing the victim's voice object right away,
// the victim is moved to the fading list so that it can decay smoothly.
func (vc *voiceCollection) requestNewSmooth(region *InstrumentRegion, channel int32, exclusiveClass int32) *voice {
	victimIndex := int32(-1)

	// If an exclusive class is assigned to the region, find a voice with the same class.
	if exclusiveClass != 0 {
		for i := int32(0); i < vc.activeVoiceCount; i++ {
			voice := vc.voices[i]
			if voice.exclusiveClass == exclusiveClass && voice.channel == channel {
				victimIndex = i
				break
			}
		}
	}

	if victimIndex < 0 {
		// If the number of active voices is less than the limit, use a free one.
		if int(vc.activeVoiceCount) < len(vc.voices) {
			free := vc.voices[vc.activeVoiceCount]
			vc.activeVoiceCount++
			return free
		}

		// Too many active voices...
		// Find one which has the lowest priority.
		var lowestPriority float32 = math.MaxFloat32
		for i := int32(0); i < vc.activeVoiceCount; i++ {
			voice := vc.voices[i]
			priority := voice.getPriority()
			if priority < lowestPriority {
				lowestPriority = priority
				victimIndex = i
			} else if priority == lowestPriority {
				// Same priority...
				// The older one should be more suitable for reuse.
				if voice.voiceLength > vc.voices[victimIndex].voiceLength {
					victimIndex = i
				}
			}
		}
	}

	victim := vc.voices[victimIndex]

	// If the fading list is full, drop the oldest tail to make room.
	// This bounds the extra resources used by tails; the dropped voice has
	// already faded for a while, so cutting it is the least audible option.
	if int(vc.fadeVoiceCount) == len(vc.fading) {
		vc.inactive = append(vc.inactive, vc.fading[0])
		copy(vc.fading[0:], vc.fading[1:vc.fadeVoiceCount])
		vc.fading[vc.fadeVoiceCount-1] = nil
		vc.fadeVoiceCount--
	}

	// The victim keeps sounding as a short fade-out tail.
	victim.beginFadeOut(vc.synthesizer.voiceStealingFadeLength)
	vc.fading[vc.fadeVoiceCount] = victim
	vc.fadeVoiceCount++

	// The new note is assigned a different voice object so that the victim's
	// object can keep rendering its tail. There is always at least one
	// inactive object: the number of objects in use (active + fading) is
	// strictly less than the total here.
	replacement := vc.inactive[len(vc.inactive)-1]
	vc.inactive = vc.inactive[:len(vc.inactive)-1]
	vc.voices[victimIndex] = replacement
	replacement.fadeInPending = vc.synthesizer.voiceStealingFadeLength

	return replacement
}

func (vc *voiceCollection) process() {
	var i int32

	for {
		if i == vc.activeVoiceCount {
			break
		}

		if vc.voices[i].process() {
			i++
		} else {
			vc.activeVoiceCount--

			tmp := vc.voices[i]
			vc.voices[i] = vc.voices[vc.activeVoiceCount]
			vc.voices[vc.activeVoiceCount] = tmp
		}
	}

	// Process the fade-out tails; finished ones go back to the inactive stack.
	i = 0
	for {
		if i == vc.fadeVoiceCount {
			return
		}

		if vc.fading[i].process() {
			i++
		} else {
			vc.fadeVoiceCount--

			finished := vc.fading[i]
			vc.fading[i] = vc.fading[vc.fadeVoiceCount]
			vc.fading[vc.fadeVoiceCount] = nil
			vc.inactive = append(vc.inactive, finished)
		}
	}
}

func (vc *voiceCollection) clear() {
	vc.activeVoiceCount = 0

	for i := int32(0); i < vc.fadeVoiceCount; i++ {
		vc.inactive = append(vc.inactive, vc.fading[i])
		vc.fading[i] = nil
	}
	vc.fadeVoiceCount = 0
}
