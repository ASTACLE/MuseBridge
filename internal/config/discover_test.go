package config

import "testing"

func TestParseTailscaleStatus(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "normal with trailing dot",
			in:   `{"Self":{"DNSName":"fake-pc.example.ts.net."}}`,
			want: "https://fake-pc.example.ts.net:9443/mcp",
		},
		{
			name: "no trailing dot",
			in:   `{"Self":{"DNSName":"fake-pc.example.ts.net"}}`,
			want: "https://fake-pc.example.ts.net:9443/mcp",
		},
		{
			name: "empty DNS name (stopped or MagicDNS off)",
			in:   `{"Self":{"DNSName":""}}`,
			want: "",
		},
		{
			name: "missing Self",
			in:   `{"BackendState":"Stopped"}`,
			want: "",
		},
		{
			name: "malformed JSON",
			in:   `not json`,
			want: "",
		},
		{
			name: "empty output",
			in:   ``,
			want: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseTailscaleStatus([]byte(tc.in)); got != tc.want {
				t.Fatalf("parseTailscaleStatus(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
