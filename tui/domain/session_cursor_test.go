package domain

import (
	"strings"
	"testing"
	"time"
)

func TestSessionCursorOrdersNewestFirstThenByID(t *testing.T) {
	now := time.Unix(1000, 0)
	newer := SessionCursor{UpdatedAt: now.Add(time.Second), ID: "b"}
	older := SessionCursor{UpdatedAt: now, ID: "a"}
	twin := SessionCursor{UpdatedAt: now, ID: "c"}
	if !newer.Before(older) || older.Before(newer) || !older.Before(twin) || twin.Before(older) || older.Before(older) {
		t.Fatal("the list is not newest first, then by ID")
	}
	if !(SessionCursor{}).IsZero() || older.IsZero() {
		t.Fatal("only the empty cursor starts the list")
	}
}

func TestNewSessionTitleTakesOneShortLine(t *testing.T) {
	if title, err := NewSessionTitle("  Notas de la versión  "); err != nil || title != "Notas de la versión" {
		t.Fatalf("%q %v", title, err)
	}
	if _, err := NewSessionTitle(strings.Repeat("ñ", MaxSessionTitleRunes)); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "   ", "two\nlines", "bell\a", "nul\x00", "\xff", strings.Repeat("a", MaxSessionTitleRunes+1)} {
		if _, err := NewSessionTitle(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestOnlyFourModesArePolicyOnly(t *testing.T) {
	for _, mode := range []WorkMode{ModeNormal, ModeReview, ModeWriter, ModeResearch} {
		if !mode.IsPolicy() || mode.StartsCeremony() {
			t.Errorf("%s is a policy", mode)
		}
	}
	for _, mode := range []WorkMode{"", "bad", ModeDebug, ModeDelivery, ModeIncident, ModeRepair, ModeImprove, ModePlan, ModeTask, ModeCeremony} {
		if mode.IsPolicy() {
			t.Errorf("%q is not a policy", mode)
		}
	}
}
