package snapshot

import "testing"

// TestServerVersionToken pins the manifest's pg_server_version extraction:
// the design's manifest example records a version ("16.x"), not the literal
// product name "PostgreSQL" — which would carry no diagnostic value.
func TestServerVersionToken(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{`PostgreSQL 16.14 (Debian 16.14-1.pgdg120+1) x86_64-pc-linux-gnu, compiled by gcc`, "16.14"},
		{`PostgreSQL 17.2 on x86_64-pc-linux-gnu, compiled by gcc`, "17.2"},
		{`PostgreSQL 16.3`, "16.3"},
		{`PostgreSQL`, ""},
		{``, ""},
	}
	for _, tc := range cases {
		if got := serverVersionToken(tc.in); got != tc.want {
			t.Errorf("serverVersionToken(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
