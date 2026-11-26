//go:build !windows && !darwin

package apptoken

import (
	"errors"
	"testing"
)

func TestUnsupportedOnThisOS(t *testing.T) {
	s := New(t.TempDir())
	if err := s.Save("x"); !errors.Is(err, ErrUnsupported) {
		t.Fatal(err)
	}
	if _, ok, err := s.Load(); ok || err != nil {
		t.Fatal(ok, err)
	}
	if s.Clear() != nil {
		t.Fatal("Clear")
	}
}
