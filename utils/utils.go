package utils

import (
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// DrainTimer stops t and clears any value already delivered to t.C, so the
// timer can be safely Reset. Call only from the goroutine that owns t; it is
// not safe if another goroutine may be receiving on t.C.
func DrainTimer(t *time.Timer) {
	// interrupt current wait and restart with new duration
	if !t.Stop() {
		select {
		case <-t.C:
		default:
		}
	}
}

func boolToInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// Returns boolean on whether the current time if after the passed time t
func isExpired(t time.Time) bool {
	return time.Now().Compare(t) == 1
}

// parses a string returning its base 10, int64 value
//
// on error, returns 0 and error
func StrToInt(s string) (int64, error) {
	return strconv.ParseInt(s, 10, 64)
}

// Chunks message with given limit
// whitespace aware only cutting on the last space before limit
func chunkMessage(s string, max int) []string {
	var chunks []string
	// avoid infinite loop
	if max <= 0 {
		return nil
	}

	for len(s) > 0 {
		// Drop whitespace at the start of each chunk.
		s = strings.TrimLeftFunc(s, unicode.IsSpace)
		if s == "" {
			break
		}

		cut := len(s)   // byte offset where this chunk ends
		lastSpace := -1 // byte offset of the last whitespace seen
		n := 0          // runes counted so far

		for i, r := range s {
			if n == max {
				cut = i
				break
			}
			if unicode.IsSpace(r) {
				lastSpace = i
			}
			n++
		}

		// Whatever is left fits in one chunk.
		if cut == len(s) {
			chunks = append(chunks, s)
			break
		}

		// If the limit falls inside a word, go back to the last space.
		// If there is no space (one long word), split at the limit.
		next, _ := utf8.DecodeRuneInString(s[cut:])
		if !unicode.IsSpace(next) && lastSpace > 0 {
			cut = lastSpace
		}

		chunks = append(chunks, strings.TrimRightFunc(s[:cut], unicode.IsSpace))
		s = s[cut:]
	}

	return chunks
}
