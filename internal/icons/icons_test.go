package icons

import "testing"

func TestIcons(t *testing.T) {
	seen := map[string]bool{}
	for _, ic := range All {
		if ic.Key == "" || ic.Name == "" || seen[ic.Key] || len(ic.Lines) == 0 || len(ic.Lines) != len(ic.Closed) {
			t.Fatalf("bad icon %+v", ic.Key)
		}
		seen[ic.Key] = true
		for _, l := range ic.Lines {
			if len(l) < 2 {
				t.Errorf("%s: polyline of %d points", ic.Key, len(l))
			}
			for _, p := range l {
				if p.X < -0.01 || p.X > 1.01 || p.Y < -0.01 || p.Y > 1.01 {
					t.Errorf("%s: point outside the square %v", ic.Key, p)
				}
			}
		}
	}
	if Get("school") == nil || Get("no such icon") != nil {
		t.Error("Get")
	}
}
