package config

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"strings"
	"time"
)

// shareTokenBytes is the entropy of a share token (256 bits).
const shareTokenBytes = 32

// NewShareToken returns a random URL-safe token for a share link.
func NewShareToken() (string, error) {
	b := make([]byte, shareTokenBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// ValidShareToken reports whether tok matches a configured share link.
// Every link is compared in constant time so timing doesn't leak how much
// of a token matched.
func ValidShareToken(c *Config, tok string) bool {
	if c == nil || tok == "" {
		return false
	}
	ok := 0
	for _, l := range c.ShareLinks {
		ok |= subtle.ConstantTimeCompare([]byte(l.Token), []byte(tok))
	}
	return ok == 1
}

// AddShareLink creates a new share link named name and returns it.
func AddShareLink(c *Config, name string) (ShareLink, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Shared view"
	}
	tok, err := NewShareToken()
	if err != nil {
		return ShareLink{}, err
	}
	link := ShareLink{Name: name, Token: tok, Created: time.Now().UTC().Format(time.RFC3339)}
	c.ShareLinks = append(c.ShareLinks, link)
	return link, nil
}

// RemoveShareLink revokes the link with the given token.
func RemoveShareLink(c *Config, tok string) error {
	for i, l := range c.ShareLinks {
		if subtle.ConstantTimeCompare([]byte(l.Token), []byte(tok)) == 1 {
			c.ShareLinks = append(c.ShareLinks[:i:i], c.ShareLinks[i+1:]...)
			return nil
		}
	}
	return errors.New("share link not found")
}
