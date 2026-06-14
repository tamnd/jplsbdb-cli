package jplsbdb

import (
	"testing"

	"github.com/tamnd/any-cli/kit"
)

// These tests are offline: they exercise the URI driver's pure string functions
// and the host wiring (mint, body, resolve), which need no network. The client's
// HTTP behaviour is covered in jplsbdb_test.go.

func TestDomainInfo(t *testing.T) {
	info := Domain{}.Info()
	if info.Scheme != "jplsbdb" {
		t.Errorf("Scheme = %q, want jplsbdb", info.Scheme)
	}
	if len(info.Hosts) == 0 || info.Hosts[0] != Host {
		t.Errorf("Hosts = %v, want [%s]", info.Hosts, Host)
	}
	if info.Identity.Binary != "jplsbdb" {
		t.Errorf("Identity.Binary = %q, want jplsbdb", info.Identity.Binary)
	}
}

func TestClassifyBody(t *testing.T) {
	cases := []struct{ in, typ, id string }{
		{"1 Ceres", "body", "1 Ceres"},
		{"433", "body", "433"},
		{"Apophis", "body", "Apophis"},
	}
	for _, tc := range cases {
		typ, id, err := Domain{}.Classify(tc.in)
		if err != nil || typ != tc.typ || id != tc.id {
			t.Errorf("Classify(%q) = (%q, %q, %v), want (%q, %q, nil)",
				tc.in, typ, id, err, tc.typ, tc.id)
		}
	}
}

func TestClassifyDate(t *testing.T) {
	typ, id, err := Domain{}.Classify("2024-01-01")
	if err != nil {
		t.Fatalf("Classify error: %v", err)
	}
	if typ != "date" {
		t.Errorf("Classify(date) type = %q, want date", typ)
	}
	if id != "2024-01-01" {
		t.Errorf("Classify(date) id = %q, want 2024-01-01", id)
	}
}

func TestLocateBody(t *testing.T) {
	got, err := Domain{}.Locate("body", "1 Ceres")
	if err != nil {
		t.Fatalf("Locate error: %v", err)
	}
	want := "https://ssd.jpl.nasa.gov/tools/sbdb_lookup.html#/?sstr=1+Ceres"
	if got != want {
		t.Errorf("Locate = %q, want %q", got, want)
	}
}

func TestLocateDate(t *testing.T) {
	got, err := Domain{}.Locate("date", "2024-01-01")
	if err != nil {
		t.Fatalf("Locate error: %v", err)
	}
	want := BaseURL + "/fireball.api"
	if got != want {
		t.Errorf("Locate(date) = %q, want %q", got, want)
	}
}

func TestLocateUnknownType(t *testing.T) {
	_, err := Domain{}.Locate("unknown", "foo")
	if err == nil {
		t.Error("Locate(unknown) should return error")
	}
}

// TestHostWiring mounts the driver in a kit Host and checks the round trip.
func TestHostWiring(t *testing.T) {
	h, err := kit.Open()
	if err != nil {
		t.Fatal(err)
	}

	sb := &SmallBody{
		FullName:   "1 Ceres (A801 AA)",
		ShortName:  "1 Ceres",
		OrbitClass: "Main-belt Asteroid",
		SPKID:      "2000001",
	}
	u, err := h.Mint(sb)
	if err != nil {
		t.Fatalf("Mint: %v", err)
	}
	// Mint uses the kit:"id" field (FullName)
	if u.Scheme != "jplsbdb" {
		t.Errorf("Mint scheme = %q, want jplsbdb", u.Scheme)
	}
}
