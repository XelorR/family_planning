package jsonascii

import (
	"encoding/json"
	"testing"
)

func TestMarshal(t *testing.T) {
	in := map[string]string{"p": "/storage/emulated/0/Sync/Семья 😀"}
	s := Marshal(in)
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			t.Fatalf("not ASCII: %s", s)
		}
	}
	var out map[string]string
	if err := json.Unmarshal([]byte(s), &out); err != nil || out["p"] != in["p"] {
		t.Fatalf("round trip: %v %q", err, out["p"])
	}
}
