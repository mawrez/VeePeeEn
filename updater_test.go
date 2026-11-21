package main

import (
	"encoding/hex"
	"testing"
)

func TestUpdateTokenXOR(t *testing.T) {
	tok := []byte("github_pat_EXAMPLE123")
	key := make([]byte, len(tok))
	x := make([]byte, len(tok))
	for i := range tok {
		key[i] = byte(i*37 + 11)
		x[i] = tok[i] ^ key[i]
	}
	updTokA, updTokB = hex.EncodeToString(x), hex.EncodeToString(key)
	if got := updateToken(); got != string(tok) {
		t.Fatalf("got %q", got)
	}
	updTokA, updTokB = "", ""
	if updateToken() != "" {
		t.Fatal("empty build must disable the updater")
	}
}
