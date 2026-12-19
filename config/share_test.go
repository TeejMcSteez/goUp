package config_test

import (
	"goUp/config"
	"testing"
)

func TestShareLinks_AddValidateRemove(t *testing.T) {
	c := &config.Config{}
	link, err := config.AddShareLink(c, "  family  ")
	if err != nil {
		t.Fatalf("AddShareLink: %v", err)
	}
	if link.Name != "family" || len(link.Token) < 40 || link.Created == "" {
		t.Fatalf("unexpected link %+v", link)
	}
	if !config.ValidShareToken(c, link.Token) {
		t.Fatal("new token should be valid")
	}
	for _, bad := range []string{"", "nope", link.Token[:10]} {
		if config.ValidShareToken(c, bad) {
			t.Fatalf("token %q should be invalid", bad)
		}
	}

	clone := c.Clone()
	if err := config.RemoveShareLink(clone, link.Token); err != nil {
		t.Fatalf("RemoveShareLink: %v", err)
	}
	if config.ValidShareToken(clone, link.Token) {
		t.Fatal("removed token should be invalid")
	}
	if !config.ValidShareToken(c, link.Token) {
		t.Fatal("removing from a clone must not touch the original")
	}
	if err := config.RemoveShareLink(clone, link.Token); err == nil {
		t.Fatal("removing an unknown token should fail")
	}
}

func TestShareLinks_DefaultName(t *testing.T) {
	c := &config.Config{}
	link, err := config.AddShareLink(c, "")
	if err != nil {
		t.Fatalf("AddShareLink: %v", err)
	}
	if link.Name == "" {
		t.Fatal("empty name should get a default")
	}
}
