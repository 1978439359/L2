//go:build windows

package main

import "testing"

// TestAboutLayoutFitsBody pins the About page's vertical budget (L fork: four
// cards, no link card, no footer sentence).
func TestAboutLayoutFitsBody(t *testing.T) {
	c1, c2, c3, c4 := aboutLayout(shellBodyY)
	if c1 != shellBodyY {
		t.Fatalf("first card starts at %v, want the body top %v", c1, shellBodyY)
	}
	for i, got := range []float64{c2, c3, c4} {
		want := c1 + float64(i+1)*(aboutCardH+aboutGap)
		if got != want {
			t.Fatalf("card %d starts at %v, want %v", i+2, got, want)
		}
	}
	if bottom := c4 + aboutCardH; bottom > shellBodyY+shellBodyH {
		t.Fatalf("last card ends at %v, past the body bottom", bottom)
	}
}

// TestNoRemoteUpdateSource: a personal build has no update source, so nothing
// can be checked or downloaded.
func TestNoRemoteUpdateSource(t *testing.T) {
	if updateSourceConfigured() {
		t.Fatal("update source must be empty by default")
	}
}
