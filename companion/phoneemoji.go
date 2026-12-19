package main

// Emoji the game's fonts can't draw (they came out as "?" on the phone): the common ones become
// text ("😏" -> ";)"), the rest are dropped. Variation selectors, skin tones and joiners go too.

import "strings"

var emojiWords = map[rune]string{
	0x1F600: ":D", 0x1F601: ":D", 0x1F603: ":D", 0x1F604: ":D", 0x1F606: "xD", 0x1F605: "^^'",
	0x1F602: "haha", 0x1F923: "haha", 0x1F642: ":)", 0x1F60A: ":)", 0x263A: ":)", 0x1F643: ":)",
	0x1F609: ";)", 0x1F60F: ";)", 0x1F61C: ";P", 0x1F61B: ":P", 0x1F61D: "xP", 0x1F60B: ":P",
	0x1F60D: "<3", 0x1F618: ":*", 0x1F617: ":*", 0x1F619: ":*", 0x1F61A: ":*", 0x1F970: "<3",
	0x2764: "<3", 0x1F496: "<3", 0x1F495: "<3", 0x1F497: "<3", 0x1F493: "<3", 0x1F49C: "<3",
	0x1F499: "<3", 0x1F49B: "<3", 0x1F49A: "<3", 0x1F5A4: "<3", 0x1F48B: ":*", 0x1F494: "</3",
	0x1F622: ":(", 0x1F62D: ":'(", 0x1F61E: ":(", 0x1F614: ":(", 0x1F641: ":(", 0x2639: ":(",
	0x1F620: ">:(", 0x1F621: ">:(", 0x1F624: ">:(", 0x1F92C: ">:(", 0x1F612: "-_-", 0x1F644: "-_-",
	0x1F611: "-_-", 0x1F610: ":|", 0x1F62E: ":O", 0x1F62F: ":O", 0x1F632: ":O", 0x1F631: ":O",
	0x1F633: "o_o", 0x1F914: "hmm", 0x1F60E: "B)", 0x1F608: ">:)", 0x1F607: "O:)", 0x1F634: "zzz",
	0x1F937: "*shrug*", 0x1F926: "*facepalm*", 0x1F44D: "(y)", 0x1F44E: "(n)", 0x1F44C: "ok",
	0x1F64F: "*please*", 0x1F44B: "*waves*", 0x1F525: "*fire*", 0x1F4AF: "100", 0x1F389: "*party*",
	0x1F37A: "*beer*", 0x1F37B: "*cheers*", 0x1F942: "*cheers*", 0x1F377: "*wine*", 0x1F4B0: "$$",
	0x1F4B5: "$$", 0x1F4B8: "$$", 0x1F480: "*dead*", 0x1F440: "*eyes*", 0x1F4AA: "*flex*",
	0x2728: "*", 0x2B50: "*", 0x1F31F: "*", 0x1F60C: ":)", 0x1F917: "*hug*", 0x1F92D: "*giggles*",
}

func emojiText(s string) string {
	var b strings.Builder
	changed := false
	rs := []rune(s)
	for i, r := range rs {
		switch {
		case r == 0xFE0F || r == 0xFE0E || r == 0x200D || (r >= 0x1F3FB && r <= 0x1F3FF):
			changed = true
		case emojiWords[r] != "":
			changed = true
			w := emojiWords[r]
			if i > 0 && rs[i-1] != ' ' && b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(w)
		case r >= 0x1F000 && r <= 0x1FAFF, r >= 0x2600 && r <= 0x27BF, r >= 0x2B00 && r <= 0x2BFF:
			changed = true
		default:
			b.WriteRune(r)
		}
	}
	if !changed {
		return s
	}
	if out := strings.Join(strings.Fields(b.String()), " "); out != "" {
		return out
	}
	return "(emoji)" // nothing else was said
}
