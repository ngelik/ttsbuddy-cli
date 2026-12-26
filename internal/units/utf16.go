package units

import "unicode/utf16"

// Match the service's JavaScript string.length without allocating a UTF-16 copy.
func UTF16Units(text string) int {
	n := 0
	for _, r := range text {
		n += utf16.RuneLen(r)
	}
	return n
}
