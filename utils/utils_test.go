package utils

import (
	"slices"
	"testing"
	"time"
)

func TestIsExpired(t *testing.T) {
	if !IsExpired(time.Now().Add(-time.Hour)) {
		t.Error("Expected past time to be expired")
	}
	if IsExpired(time.Now().Add(time.Hour)) {
		t.Error("Expected future time to not be expired")
	}
}

func TestChunkMessage(t *testing.T) {
	cases := []struct {
		name string
		in   string
		max  int
		want []string
	}{
		{"fits", "hello world", 20, []string{"hello world"}},
		{"splits on space", "hello world foo", 11, []string{"hello world", "foo"}},
		{"long word hard split", "abcdefghij", 4, []string{"abcd", "efgh", "ij"}},
		{"counts runes not bytes", "héllo wörld", 5, []string{"héllo", "wörld"}},
		{"trims whitespace", "  a  b  ", 2, []string{"a", "b"}},
		{"zero max", "abc", 0, nil},
		{"empty", "", 5, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ChunkMessage(tc.in, tc.max)
			if !slices.Equal(got, tc.want) {
				t.Errorf("ChunkMessage(%q, %d) = %q, want %q", tc.in, tc.max, got, tc.want)
			}
		})
	}
}

func TestBoolToInt(t *testing.T) {
	if BoolToInt(true) != 1 || BoolToInt(false) != 0 {
		t.Error("BoolToInt should map true->1, false->0")
	}
}
