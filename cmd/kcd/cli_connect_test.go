package main

import "testing"

func TestParseConnectTarget(t *testing.T) {
	const mac = "AA:BB:CC:DD:EE:FF"
	cases := []struct {
		name    string
		args    []string
		flag    string
		wantIP  string
		wantBT  string
		wantErr bool
	}{
		{name: "mac positional", args: []string{mac}, wantBT: mac},
		{name: "ip positional", args: []string{"192.0.2.10"}, wantIP: "192.0.2.10"},
		{name: "flag mac", flag: mac, wantBT: mac},
		{name: "flag with positional", args: []string{mac}, flag: mac, wantErr: true},
		{name: "missing target", wantErr: true},
		{name: "invalid target", args: []string{"not-an-address"}, wantErr: true},
		{name: "invalid flag", flag: "AA:BB", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ip, bt, err := parseConnectTarget(tc.args, tc.flag)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("parseConnectTarget(%v, %q) = (%q, %q), want error", tc.args, tc.flag, ip, bt)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseConnectTarget: %v", err)
			}
			if ip != tc.wantIP || bt != tc.wantBT {
				t.Fatalf("parseConnectTarget = (%q, %q), want (%q, %q)", ip, bt, tc.wantIP, tc.wantBT)
			}
		})
	}
}
