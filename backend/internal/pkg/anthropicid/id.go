package anthropicid

import (
	"crypto/rand"
	"strings"
	"sync/atomic"
	"time"
)

const (
	alphabet      = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	timePartLen   = 9
	randomPartLen = 15
	// Keeps the fixed-width base62 time prefix in the same "01..." range as
	// sampled Anthropic API-key message/request IDs.
	timeBiasMs = 1806544770000
)

var fallbackCounter uint64

// Generate returns an Anthropic-style object ID: "<prefix>_" plus 24 base62
// characters. Current Anthropic message/request IDs expose a sortable leading
// time part followed by random base62 characters.
func Generate(prefix string) string {
	prefix = strings.TrimSuffix(strings.TrimSpace(prefix), "_")
	if prefix == "" {
		prefix = "msg"
	}
	return prefix + "_" + GenerateSuffix()
}

func GenerateMessageID() string {
	return Generate("msg")
}

func GenerateRequestID() string {
	return Generate("req")
}

func GenerateSuffix() string {
	var out [timePartLen + randomPartLen]byte
	writeBase62Fixed(out[:timePartLen], uint64(time.Now().UnixMilli()+timeBiasMs))
	if err := fillRandomBase62(out[timePartLen:]); err != nil {
		fillFallbackBase62(out[timePartLen:], err)
	}
	return string(out[:])
}

func writeBase62Fixed(dst []byte, value uint64) {
	for i := len(dst) - 1; i >= 0; i-- {
		dst[i] = alphabet[value%uint64(len(alphabet))]
		value /= uint64(len(alphabet))
	}
}

func fillRandomBase62(dst []byte) error {
	var buf [randomPartLen]byte
	if _, err := rand.Read(buf[:len(dst)]); err != nil {
		return err
	}
	for i, b := range buf[:len(dst)] {
		dst[i] = alphabet[int(b)%len(alphabet)]
	}
	return nil
}

func fillFallbackBase62(dst []byte, err error) {
	seed := uint64(time.Now().UnixNano()) ^ atomic.AddUint64(&fallbackCounter, 1)
	if err != nil {
		seed ^= uint64(len(err.Error())) << 32
	}
	for i := range dst {
		seed ^= seed << 13
		seed ^= seed >> 7
		seed ^= seed << 17
		dst[i] = alphabet[int(seed%uint64(len(alphabet)))]
	}
}
