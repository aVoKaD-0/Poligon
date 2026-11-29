package contracts

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
)

func TestPinnedProviderBlobs(t *testing.T) {
	raw, e := os.ReadFile("upstream.lock.json")
	if e != nil {
		t.Fatal(e)
	}
	var lock struct {
		Dependencies []struct {
			Commit string `json:"commit"`
			Files  []struct {
				Path string `json:"snapshot_path"`
				SHA  string `json:"sha256"`
			} `json:"contracts"`
		} `json:"dependencies"`
	}
	if e = json.Unmarshal(raw, &lock); e != nil {
		t.Fatal(e)
	}
	for _, dependency := range lock.Dependencies {
		if len(dependency.Commit) != 40 || len(dependency.Files) == 0 {
			t.Fatal("invalid pinned dependency")
		}
		for _, file := range dependency.Files {
			b, e := os.ReadFile("../" + file.Path)
			if e != nil {
				t.Fatal(e)
			}
			h := sha256.Sum256(b)
			if hex.EncodeToString(h[:]) != file.SHA {
				t.Fatal("changed provider blob:", file.Path)
			}
		}
	}
}
