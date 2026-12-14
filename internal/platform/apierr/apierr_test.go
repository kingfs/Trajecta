package apierr

import (
	"errors"
	"net/http"
	"testing"
)

func TestCodeTable(t *testing.T) {
	all := All()
	if len(all) == 0 {
		t.Fatal("empty registry")
	}
	for code, status := range all {
		err := New(code)
		if err.Code != code || err.Status != status || err.Message == "" {
			t.Fatalf("New(%q) = %+v", code, err)
		}
		if status < 400 || status > 599 {
			t.Fatalf("%s has non-error status %d", code, status)
		}
	}
}

func TestUnknownCodeFallsBackToInternal(t *testing.T) {
	err := New("mystery")
	if err.Code != CodeInternal || err.Status != http.StatusInternalServerError {
		t.Fatalf("New(unknown) = %+v", err)
	}
}

func TestFromWrapsUnknownErrors(t *testing.T) {
	cause := errors.New("boom")
	got := From(cause)
	if got.Code != CodeInternal || !errors.Is(got, cause) {
		t.Fatalf("From() = %+v, want internal wrapping the cause", got)
	}
	if From(nil) != nil {
		t.Fatal("From(nil) != nil")
	}
}
