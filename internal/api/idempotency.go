package api

import (
	"crypto/rand"
	"crypto/sha256"
	"fmt"
)

// Keep full speed precision and the trailing separator when language is absent.
func GenerateFromContent(text, voice string, speed float64, language ...string) string {
	var lang string
	if len(language) > 0 {
		lang = language[0]
	}
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%s|%s|%v|%s", text, voice, speed, lang)
	return fmt.Sprintf("%x", h.Sum(nil))
}

func GenerateFromStdin() string { return generateUUID() }
func GenerateNew() string       { return generateUUID() }

func generateUUID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		// Fallback: this should never happen
		panic("crypto/rand failed: " + err.Error())
	}
	// Set UUID version 4 and variant bits
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
