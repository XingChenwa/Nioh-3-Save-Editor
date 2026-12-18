// Adapted from fosiacat/ps5-save-to-pc (MIT), using mi5hmash's
// KatanaSaveDataResigner format (MIT). See NOTICE for licenses and changes.
// The PC header holds the account and per-save keys. This codec implements
// the game's two CTR passes with its own substitution table.
package main

import (
	"encoding/base64"
	"encoding/binary"
)

const (
	n3Header   = 0x158
	n3UserSize = 0x900058 // SAVEDATA00 data
)

var (
	n3SBox         = b64("HC8DU6MBSdqmzeCKGacE1AYa2kkI4vaynuEiSc57fl6gCSpjr0nOcHs8I4D6F0fyYmJsWRDMKZy1RljHRBPnONWvJ4PU1aCe43Y7hQTZ1phgZtR4U+rKDo1WU0Ti772pmxAKoROT8EMLfDmKR9/TxQ40MaauWrjn5jFDwKoP4IISTNHfi6WscMU9G46TF015Ts5jxDMOFFfw2Blbm2Fx8iszfv0sC7YjILnUkRmUBKQwE4rx0AXsXqxK1NalF3/55fYAKdeTLV4s8YGjt2M5V8Izhy2oPwLMCGd0YNjw2mdAZIdVu3/yEMkDFLWAZsuR9h95WIi8lcIGX+kJMu2bhQ==")
	n3HeaderKey1   = b64("NTEfzfhSTqJ5zFGSS1hI/g==")
	n3HeaderKey2   = b64("DoyVzWMp9sJT7Po01bR/Xg==")
	n3HeaderState1 = b64("G9/dVyfLzoc66sKe4FspJQ==")
	n3HeaderState2 = b64("/UxAoo7OGYt3AbwMFLdXvQ==")
	n3DataKey0     = b64("VFtevf14Q1V8fXxydMdEkQ==")
	n3DataState0   = b64("Vwd4cd/s6OSHYsd+afkEXQ==")
	n3KeyOffsets   = [4]int{0x49, 0x59, 0x69, 0x79} // data key 1, state 1, key 2, state 2
)

func b64(s string) []byte {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

// n3Expand is the AES-128 key schedule with the custom S-box.
func n3Expand(key []byte) [44]uint32 {
	rcon := [11]uint32{0, 0x01000000, 0x02000000, 0x04000000, 0x08000000, 0x10000000, 0x20000000, 0x40000000, 0x80000000, 0x1b000000, 0x36000000}
	var w [44]uint32
	for i := 0; i < 4; i++ {
		w[i] = binary.BigEndian.Uint32(key[i*4:])
	}
	for i := 4; i < 44; i++ {
		t := w[i-1]
		if i&3 == 0 {
			t = t<<8 | t>>24
			t = uint32(n3SBox[t>>24])<<24 | uint32(n3SBox[t>>16&0xff])<<16 | uint32(n3SBox[t>>8&0xff])<<8 | uint32(n3SBox[t&0xff])
			t ^= rcon[i>>2]
		}
		w[i] = w[i-4] ^ t
	}
	return w
}

func xtime(x byte) byte { return x<<1 ^ byte(int8(x)>>7)&0x1b }

func n3Block(s *[16]byte, w *[44]uint32) {
	add := func(r int) {
		for i := 0; i < 4; i++ {
			k := w[r*4+i]
			s[i*4] ^= byte(k >> 24)
			s[i*4+1] ^= byte(k >> 16)
			s[i*4+2] ^= byte(k >> 8)
			s[i*4+3] ^= byte(k)
		}
	}
	sub := func() {
		for i := range s {
			s[i] = n3SBox[s[i]]
		}
	}
	shift := func() {
		s[1], s[5], s[9], s[13] = s[5], s[9], s[13], s[1]
		s[2], s[10], s[6], s[14] = s[10], s[2], s[14], s[6]
		s[3], s[7], s[11], s[15] = s[15], s[3], s[7], s[11]
	}
	add(0)
	for r := 1; r <= 10; r++ {
		sub()
		shift()
		if r < 10 {
			for i := 0; i < 16; i += 4 {
				a0, a1, a2, a3 := s[i], s[i+1], s[i+2], s[i+3]
				s[i] = a1 ^ a2 ^ a3 ^ xtime(a0^a1)
				s[i+1] = a0 ^ a2 ^ a3 ^ xtime(a1^a2)
				s[i+2] = a0 ^ a1 ^ a3 ^ xtime(a2^a3)
				s[i+3] = a0 ^ a1 ^ a2 ^ xtime(a3^a0)
			}
		}
		add(r)
	}
}

// n3CTR en/decrypts d in place: counter block = state[:12] + big-endian u32 counter.
func n3CTR(d, state, key []byte) {
	w := n3Expand(key)
	ctr := binary.BigEndian.Uint32(state[12:])
	var b [16]byte
	for o := 0; o < len(d); o += 16 {
		copy(b[:12], state[:12])
		binary.BigEndian.PutUint32(b[12:], ctr)
		n3Block(&b, &w)
		for i := 0; i < 16 && o+i < len(d); i++ {
			d[o+i] ^= b[i]
		}
		ctr++
	}
}

func n3CryptHeader(h []byte) {
	n3CTR(h, n3HeaderState1, n3HeaderKey1)
	n3CTR(h, n3HeaderState2, n3HeaderKey2)
}

func n3Keys(h []byte) (k1, s1, k2, s2 []byte) {
	o := n3KeyOffsets
	return h[o[0] : o[0]+16], h[o[1] : o[1]+16], h[o[2] : o[2]+16], h[o[3] : o[3]+16]
}

// Decode into a private copy. Retain the original envelope for write-back.
func pcTransform(header, data []byte) {
	k1, s1, k2, s2 := n3Keys(header)
	n3CTR(k1, n3DataState0, n3DataKey0)
	n3CTR(s1, n3DataState0, n3DataKey0)
	n3CTR(k2, s1, k1)
	n3CTR(s2, s1, k1)
	// The original PC writer leaves the final partial body block untouched.
	data = data[:len(data)&^15]
	n3CTR(data, s2, k2)
	n3CTR(data, s1, k1)
}
